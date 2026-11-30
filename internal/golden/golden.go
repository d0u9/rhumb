// Package golden compares test output with golden files.
package golden

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// CheckDir compares expected, by path under base, with the .golden
// files there, or rewrites them when update is set. A .golden file nothing
// expects is stale.
func CheckDir(t *testing.T, base string, expected map[string][]byte, update bool) {
	t.Helper()
	for name, want := range expected {
		file := filepath.Join(base, name)
		if update {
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
		if err != nil || e.IsDir() || filepath.Ext(path) != ".golden" {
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
