package confgen

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestManifestDialCredential(t *testing.T) {
	tests := []struct{ name, credential, problem string }{
		{"default", "", ""},
		{"own", ", credential: own", ""},
		{"none", ", credential: none", ""},
		{"unknown", ", credential: maybe", `dial "example": credential "maybe" is not "own" or "none"`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), ManifestFilename)
			writeFile(t, file, "dials:\n  example: {service: example-server, port: web"+tc.credential+"}\n")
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
			if got, want := m.Dials["example"].CarriesCredential(), tc.name != "none"; got != want {
				t.Fatalf("CarriesCredential = %v, want %v", got, want)
			}
		})
	}
}

func TestManifestDialValues(t *testing.T) {
	file := filepath.Join(t.TempDir(), ManifestFilename)
	writeFile(t, file, "dials:\n  example: {service: example-server, port: web, values: {}}\n")
	m, err := loadManifest(file)
	if err != nil {
		t.Fatal(err)
	}
	if !m.Dials["example"].Wants.Wants(UpstreamValues) {
		t.Fatal("dial does not request values")
	}
	writeFile(t, file, "dials:\n  example: {service: example-server, port: web, unknown: {}}\n")
	if _, err := loadManifest(file); err == nil || !strings.Contains(err.Error(), `unknown dial "example" field "unknown"`) {
		t.Fatalf("unknown field: %v", err)
	}
}
