package engine

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/secretstore"
	"github.com/d0u9/rhumb/target"
)

var updateRender = flag.Bool("update", false, "rewrite render golden files")

func TestRenderGolden(t *testing.T) {
	roots := goldenRoots(t)
	expected := map[string][]byte{}
	for name, root := range roots {
		l, err := Load(root)
		if err != nil {
			expected[filepath.Join(name, "load-error.golden")] = []byte(err.Error() + "\n")
			continue
		}
		if name != "examples" {
			// Graph-only fixtures intentionally declare no templates. Give
			// only those services a synthetic context template in a copy.
			copyRoot := t.TempDir()
			if err := os.CopyFS(copyRoot, os.DirFS(root)); err != nil {
				t.Fatal(err)
			}
			root = copyRoot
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
	checkGoldenDir(t, filepath.Join("testdata", "render"), expected)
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

// checkGoldenDir compares expected, by path under base, with the files
// there, or rewrites them under -update. A file nothing expects is stale.
func checkGoldenDir(t *testing.T, base string, expected map[string][]byte) {
	t.Helper()
	for name, want := range expected {
		file := filepath.Join(base, name)
		if *updateRender {
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, want, 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		got, err := os.ReadFile(file)
		if err != nil {
			t.Errorf("%s: %v; use -update for the initial baseline", name, err)
			continue
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s differs\nwant:\n%s\ngot:\n%s", name, got, want)
		}
	}
	err := filepath.WalkDir(base, func(path string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		name, err := filepath.Rel(base, path)
		if err != nil {
			return err
		}
		if _, ok := expected[name]; !ok {
			t.Errorf("stale golden: %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
