package cli

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
)

func TestRepoNamesNoConsumer(t *testing.T) {
	// go test runs in the package directory; the module root is its parent.
	root := ".."
	// Escape one byte per spelling so this file follows the same scan rules.
	forbidden := regexp.MustCompile(`(?i)\bd\x67s\b|conf\x20repository|export\x66low|Migrate\x20tab`)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			// A worktree is the checkout of another branch.
			if entry.Name() == ".git" || path == filepath.Join(root, ".claude", "worktrees") {
				return filepath.SkipDir
			}
			return nil
		}
		if !slices.Contains([]string{".go", ".md", ".yaml", ".tmpl", ".toml"}, filepath.Ext(path)) {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for line, text := range bytes.Split(data, []byte{'\n'}) {
			if forbidden.Match(text) {
				t.Errorf("%s:%d: names a consumer or private configuration", path, line+1)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
