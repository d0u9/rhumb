package engine

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/internal/golden"
	"github.com/d0u9/rhumb/secretstore"
)

// Uses the render golden suite's -update flag; random values never enter a golden.
func TestSecretsGolden(t *testing.T) {
	roots := golden.Roots(t)
	expected := map[string][]byte{}
	for name, root := range roots {
		l, err := Load(golden.FakeRoot(t, root))
		if err != nil {
			expected[filepath.Join(name, "load-error.golden")] = []byte(err.Error() + "\n")
			continue
		}
		paths := ImpliedSecrets(l.Inv, l.Manifests, l.Derived)
		generated, _ := GeneratedSecrets(l.Resolved, l.Manifests, paths)
		writable := map[secretstore.Path]bool{}
		for _, p := range generated {
			writable[p] = true
		}
		dir := t.TempDir()
		if err := GenerateSecrets(dir, paths, l.Resolved, l.Manifests); err != nil {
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
			printable := len(value) == 32 && strings.Trim(string(value), "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789") == ""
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
	golden.CheckDir(t, filepath.Join("testdata", "secrets"), expected, *updateRender)
}
