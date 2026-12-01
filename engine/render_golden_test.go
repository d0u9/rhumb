package engine

import (
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/internal/golden"
	"github.com/d0u9/rhumb/secretstore"
	"github.com/d0u9/rhumb/target"
)

var updateRender = flag.Bool("update", false, "rewrite render golden files")

func TestRenderGolden(t *testing.T) {
	roots := golden.Roots(t)
	expected := map[string][]byte{}
	for name, root := range roots {
		root = golden.FakeRoot(t, root)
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
		if name == "reverse-exit-one-process" {
			readProcessMembers(t, root, l)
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
		renderer := Renderer{Data: l, RootPath: root, Secrets: SecretsAt(secrets)}
		targets := target.List(l.Resolved, l.Derived)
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

func readProcessMembers(t *testing.T, root string, l Loaded) {
	t.Helper()
	for _, node := range l.Inv.Nodes {
		for _, proc := range node.Processes {
			for _, file := range l.Manifests[proc.Service].Renders() {
				path := filepath.Join(root, l.ServiceDirs[proc.Service], file.Template)
				text, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, append(text, []byte(`{{ range members }}{{ .Name }} upstream={{ toJSON .Upstream }} downstreams={{ toJSON .Downstreams }} links={{ toJSON .Links }} principals={{ toJSON .Principals }} published={{ toJSON .Published }} dials={{ toJSON .Dials }} self={{ toJSON .Self }}
{{ end }}
`)...), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}
