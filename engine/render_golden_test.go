package engine

import (
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"unicode/utf8"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/internal/golden"
	"github.com/d0u9/rhumb/secretstore"
	"github.com/d0u9/rhumb/target"
)

var updateRender = flag.Bool("update", false, "rewrite render golden files")

func TestRenderGolden(t *testing.T) {
	roots := goldenRoots(t)
	expected := map[string][]byte{}
	for name, root := range roots {
		root = fakeRoot(t, root)
		l, err := Load(root)
		if err != nil {
			expected[filepath.Join(name, "load-error.golden")] = []byte(err.Error() + "\n")
			continue
		}
		if name != "examples" {
			// Graph-only fixtures intentionally declare no templates. Give
			// only those services a synthetic context template.
			for service, manifest := range l.Manifests {
				if len(manifest.Renders()) != 0 {
					continue
				}
				manifest.Expanded = nil
				manifest.Defaults = confgen.DefaultsDocument
				manifest.Template = "test-context.tmpl"
				manifest.Output = "context.txt"
				l.Manifests[service] = manifest
				text := `{{toJSON (dict "instance" instance "node" node "upstream" upstream "upstreams" upstreams "links" links "downstreams" downstreams "members" members)}}
{{range $port, $number := (instance).ports}}{{toJSON (dict "port" $port "principals" (principals $port))}}
{{end}}`
				file := filepath.Join(root, l.ServiceDirs[service], manifest.Template)
				if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
		secrets := t.TempDir()
		paths := ImpliedSecrets(l.Inv, l.Manifests, l.Derived)
		for i, p := range paths {
			file := filepath.Join(secrets, p.String())
			if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
				t.Fatal(err)
			}
			value := filepath.ToSlash(p.String())
			if err := os.WriteFile(file, []byte(value+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if i%2 == 0 {
				if err := os.WriteFile(file+secretstore.PreviousSuffix, []byte(value+".previous\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
		renderer := Renderer{Data: l, RootPath: root, SecretsDir: secrets}
		targets := target.List(l.Inv, l.Derived)
		if len(targets) == 0 {
			t.Fatalf("%s has no targets", name)
		}
		var ids []string
		for _, tg := range targets {
			ids = append(ids, tg.Instance)
		}
		files, err := renderer.RenderAll(ids)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, f := range files {
			expected[filepath.Join(name, f.Path+".golden")] = f.Bytes
		}
	}
	golden.CheckDir(t, filepath.Join("testdata", "render"), expected, *updateRender)
}

// goldenRoots names every inventory root the engine golden tests read:
// the reverse-exit fixture, each of its variants, and the examples.
func goldenRoots(t *testing.T) map[string]string {
	t.Helper()
	roots := map[string]string{
		"reverse-exit": filepath.Join("..", "docs", "fixtures", "reverse-exit", "conf"),
		"examples":     filepath.Join("..", "examples", "conf"),
	}
	variants, err := filepath.Glob(filepath.Join("..", "docs", "fixtures", "reverse-exit", "variants", "*", "conf"))
	if err != nil {
		t.Fatal(err)
	}
	for _, root := range variants {
		roots["reverse-exit-"+filepath.Base(filepath.Dir(root))] = root
	}
	return roots
}

// realNames are the programs the fixtures and examples are written for.
// fakeRoot renames them, so no golden names a real program.
var realNames = regexp.MustCompile(`MICROBIN|microbin|Caddyfile|caddy|hysteria2|hysteria|hy2|ssserver|sslocal|\bss\b|smbpasswd|smbd|\bsmb\b|SMB|Samba|samba|realm|xray|sing-box|singbox|Shadowsocks|shadowsocks|ghcr\.io`)

var fakeNames = map[string]string{
	"MICROBIN": "PASTE", "microbin": "example-paste",
	"Caddyfile": "Proxyfile", "caddy": "example-proxy",
	"hysteria2": "example-quic", "hysteria": "example-quic", "hy2": "eq",
	"ssserver": "example-server", "sslocal": "example-local", "ss": "xs",
	"smbpasswd": "sharepasswd", "smbd": "shared", "smb": "share", "SMB": "SHARE",
	"Samba": "Example-share", "samba": "example-share",
	"realm": "example-relay", "xray": "example-tunnel",
	"sing-box": "example-app", "singbox": "example-app",
	"Shadowsocks": "Example-tunnel", "shadowsocks": "example-tunnel",
	"ghcr.io": "registry.example.com",
}

// fakeRoot copies root with every real program name in its paths and
// text files replaced by an invented one.
func fakeRoot(t *testing.T, root string) string {
	t.Helper()
	rename := func(s string) string {
		return realNames.ReplaceAllStringFunc(s, func(m string) string { return fakeNames[m] })
	}
	dst := t.TempDir()
	err := filepath.WalkDir(root, func(path string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if utf8.Valid(data) {
			data = []byte(rename(string(data)))
		}
		out := filepath.Join(dst, rename(rel))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		return os.WriteFile(out, data, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}
