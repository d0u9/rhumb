package engine

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/secretstore"
	"github.com/d0u9/rhumb/target"
)

var updateRender = flag.Bool("update", false, "rewrite render golden files")

func TestRenderGolden(t *testing.T) {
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
	expected := map[string][]byte{}
	names := make([]string, 0, len(roots))
	for name := range roots {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		root := roots[name]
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
		paths := secretstore.ImpliedPaths(l.Inv, l.Manifests, l.Derived)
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
		if err == nil {
			for _, f := range files {
				expected[filepath.Join(name, f.Path+".golden")] = f.Bytes
			}
		} else {
			// Keep the aggregate failure and still pin every target's own result.
			normalize := func(err error) []byte { return []byte(strings.ReplaceAll(err.Error(), secrets, "<secrets>") + "\n") }
			expected[filepath.Join(name, "render-error.golden")] = normalize(err)
			for _, id := range ids {
				files, err := renderer.RenderAll([]string{id})
				if err != nil {
					expected[filepath.Join(name, "errors", id+".golden")] = normalize(err)
					continue
				}
				for _, f := range files {
					expected[filepath.Join(name, f.Path+".golden")] = f.Bytes
				}
			}
		}
	}
	base := filepath.Join("testdata", "render")
	for name, want := range expected {
		file := filepath.Join(base, name)
		if *updateRender {
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, want, 0o644); err != nil {
				t.Fatal(err)
			}
		} else {
			got, err := os.ReadFile(file)
			if err != nil {
				t.Errorf("%s: %v; use -update for the initial baseline", name, err)
				continue
			}
			if !bytes.Equal(got, want) {
				t.Errorf("%s differs\nwant:\n%s\ngot:\n%s", name, got, want)
			}
		}
	}
	err = filepath.WalkDir(base, func(path string, e os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() {
			return nil
		}
		name, err := filepath.Rel(base, path)
		if err != nil {
			return err
		}
		if _, ok := expected[name]; !ok {
			t.Errorf("stale render golden: %s", name)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
