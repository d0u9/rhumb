package engine

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/secretstore"
)

// Uses the render golden suite's -update flag; random values never enter a golden.
func TestSecretsGolden(t *testing.T) {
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
	for name, root := range roots {
		l, err := Load(root)
		if err != nil {
			expected[filepath.Join(name, "load-error.golden")] = []byte(err.Error() + "\n")
			continue
		}
		paths := secretstore.ImpliedPaths(l.Inv, l.Manifests, l.Derived)
		generated, opaque := secretstore.Generated(l.Inv, l.Manifests, paths)
		if len(generated)+len(opaque) != len(paths) {
			t.Fatalf("%s: classification lost paths", name)
		}
		writable := map[secretstore.Path]bool{}
		for _, p := range generated {
			writable[p] = true
		}
		dir := t.TempDir()
		if err := secretstore.Generate(dir, paths, l.Inv, l.Manifests); err != nil {
			t.Fatal(err)
		}
		var rows strings.Builder
		for _, p := range paths {
			value, err := os.ReadFile(filepath.Join(dir, p.String()))
			if !writable[p] {
				if !os.IsNotExist(err) {
					t.Fatalf("%s: opaque path was generated: %v", p, err)
				}
				fmt.Fprintf(&rows, "%s  generated=false\n", filepath.ToSlash(p.String()))
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			// These fixtures generate either 32 printable characters or padded
			// base64. Observe the generated shape, rather than reimplement policy.
			printable := len(value) == 32
			for _, c := range value {
				if !strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789", rune(c)) {
					printable = false
				}
			}
			kind, n := "printable", len(value)
			if !printable {
				decoded, err := base64.StdEncoding.DecodeString(string(value))
				if err != nil || len(decoded) == 0 {
					t.Fatalf("%s: not printable or base64", p)
				}
				kind, n = "base64", len(decoded)
			}
			fmt.Fprintf(&rows, "%s  kind=%s bytes=%d generated=true\n", filepath.ToSlash(p.String()), kind, n)
		}
		expected[name+".golden"] = []byte(rows.String())
	}
	base := filepath.Join("testdata", "secrets")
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
				t.Errorf("%s: %v", name, err)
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
			t.Errorf("stale secrets golden: %s", name)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
