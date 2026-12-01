package confgen

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestManifestIdentity(t *testing.T) {
	tests := []struct{ name, yaml, problem string }{
		{"unknown identity", "identity: unknown\n", `identity "unknown" is not "own" or "caller"`},
		{"forwarding with own identity", "forwards: true\nidentity: own\n", `forwards and identity "own"`},
		{"caller identity with per-principal auth", "identity: caller\nauth: per-principal\n", `identity "caller" and auth "per-principal"`},
		{"caller identity with self", "identity: caller\nself:\n  example-key: {kind: opaque}\n", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), ManifestFilename)
			writeFile(t, file, tc.yaml)
			m, err := loadManifest(file)
			if tc.problem != "" {
				if err == nil || !strings.Contains(err.Error(), tc.problem) {
					t.Fatalf("error = %v, want %q", err, tc.problem)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !m.PassesIdentity() || m.Forwards || len(m.Self) != 1 {
				t.Fatalf("caller identity, transport termination, or self missing: %+v", m)
			}
		})
	}
}
