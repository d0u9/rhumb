package deploy

import (
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// backupsOf returns the contents kept in dir's backup directory for the
// file at rel there: the latest copy, the one before and every older one.
func backupsOf(t *testing.T, dir, rel string) map[string]bool {
	t.Helper()
	root := filepath.Join(dir, ".rhumb-backup")
	kept := map[string]bool{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		at, _ := filepath.Rel(root, p)
		if first, rest, _ := strings.Cut(at, "/"); first == ".previous" || strings.HasPrefix(first, ".history.") {
			at = rest
		}
		if at == rel {
			kept[readString(t, p)] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return kept
}

func mustInstall(t *testing.T, bundle string) string {
	t.Helper()
	log, err := ctlRun(t, bundle, installEnv(t), "install", "--accept-external-storage")
	if err != nil {
		t.Fatal(err, log)
	}
	return log
}

// installOver writes text to file, as an earlier version of it, and installs.
func installOver(t *testing.T, bundle, file, text string) string {
	t.Helper()
	writeGoldenInput(t, file, []byte(text), 0600)
	return mustInstall(t, bundle)
}

// A file's old backup sits where the backup of a directory of the same name
// has to go, in the archive too.
func TestBackupsSurviveAPathTurningIntoADirectory(t *testing.T) {
	dir := t.TempDir()
	mustInstall(t, buildPlaced(t, dir, []string{"a"}))
	b := buildPlaced(t, dir, []string{"a/b"})
	mustInstall(t, b)
	for _, text := range []string{"v1", "v2", "v3", "v4"} {
		installOver(t, b, filepath.Join(dir, "a", "b"), text)
	}
	kept := backupsOf(t, dir, "a/b")
	for _, text := range []string{"v1", "v2", "v3", "v4"} {
		if !kept[text] {
			t.Errorf("no backup of a/b holds %s: %v", text, kept)
		}
	}
	if !backupsOf(t, dir, "a")["x\n"] {
		t.Error("the backup of the file a is gone")
	}
}
