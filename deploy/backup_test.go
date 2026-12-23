package deploy

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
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

func TestExternalFileIsUpdatedAgainAndAgain(t *testing.T) {
	dir, www := t.TempDir(), t.TempDir()
	host := filepath.Join(www, "index.html")
	b := buildPlaced(t, dir, []string{host})
	mustInstall(t, b)
	kept := filepath.Join(dir, ".rhumb-backup", ".rhumb-external", host)
	for _, text := range []string{"v1", "v2", "v3", "v4"} {
		log := installOver(t, b, host, text)
		if want := "replacing " + host + "; a copy is in " + kept; !strings.Contains(log, want) {
			t.Errorf("not reported: %s\n%s", want, log)
		}
	}
	all := backupsOf(t, dir, filepath.Join(".rhumb-external", host))
	if len(all) != 4 || !all["v1"] || !all["v2"] || !all["v3"] || readString(t, kept) != "v4" {
		t.Errorf("backups %v", all)
	}
	if entries, err := os.ReadDir(www); err != nil || len(entries) != 1 {
		t.Errorf("left beside the target: %v %v", entries, err)
	}
	if log := mustInstall(t, b); strings.Contains(log, "replacing") || len(backupsOf(t, dir, filepath.Join(".rhumb-external", host))) != 4 {
		t.Error("an unchanged file was backed up", log)
	}
}

func TestExternalFilesOfOneNameKeepSeparateBackups(t *testing.T) {
	dir := t.TempDir()
	one, two := filepath.Join(t.TempDir(), "index.html"), filepath.Join(t.TempDir(), "index.html")
	inside := filepath.Join(dir, "index.html")
	b := buildPlaced(t, dir, []string{one, two, "index.html"})
	mustInstall(t, b)
	for file, text := range map[string]string{one: "one", two: "two", inside: "inside"} {
		writeGoldenInput(t, file, []byte(text), 0600)
	}
	mustInstall(t, b)
	backup := filepath.Join(dir, ".rhumb-backup")
	for file, text := range map[string]string{
		filepath.Join(".rhumb-external", one): "one", filepath.Join(".rhumb-external", two): "two", "index.html": "inside",
	} {
		if got := readString(t, filepath.Join(backup, file)); got != text {
			t.Errorf("backup %s holds %q", file, got)
		}
	}
}

// No output can take the name external backups are kept under.
func TestExternalBackupNameIsReserved(t *testing.T) {
	src, name := t.TempDir(), ".rhumb-external/x"
	if err := os.Mkdir(filepath.Join(src, ".rhumb-external"), 0700); err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, filepath.Join(src, name), []byte("x"), 0600)
	writeGoldenInput(t, filepath.Join(src, bundle.ManifestFile), []byte(treeManifest("/srv/docker/app", []string{name})), 0600)
	if err := Build(src, filepath.Join(t.TempDir(), "b"), Options{}); err == nil || !strings.Contains(err.Error(), "ctl's own") {
		t.Fatalf("err = %v", err)
	}
}

func TestUntrackedExternalFileIsStillRefused(t *testing.T) {
	for _, name := range []string{"index.html", "index.html.bak"} {
		dir, host := t.TempDir(), filepath.Join(t.TempDir(), name)
		writeGoldenInput(t, host, []byte("mine"), 0600)
		log, err := ctlRun(t, buildPlaced(t, dir, []string{host}), installEnv(t), "install", "--accept-external-storage")
		if err == nil || !strings.Contains(log, "untracked path "+host) || readString(t, host) != "mine" {
			t.Error(name, err, log)
		}
	}
}

func TestInterruptedInstallKeepsExternalBackup(t *testing.T) {
	dir, host := t.TempDir(), filepath.Join(t.TempDir(), "x")
	b := buildPlaced(t, dir, []string{host, "later"})
	mustInstall(t, b)
	writeGoldenInput(t, host, []byte("before"), 0600)
	later := filepath.Join(b, "files", "fb")
	if err := os.Rename(later, later+".away"); err != nil {
		t.Fatal(err)
	}
	if log, err := ctlRun(t, b, installEnv(t), "install", "--accept-external-storage"); err == nil {
		t.Fatal("installed a missing file", log)
	}
	if readString(t, host) != "x\n" || !exists(filepath.Join(dir, ".rhumb-placing")) {
		t.Fatal("install did not stop after replacing the external file")
	}
	if err := os.Rename(later+".away", later); err != nil {
		t.Fatal(err)
	}
	mustInstall(t, b)
	if !backupsOf(t, dir, filepath.Join(".rhumb-external", host))["before"] {
		t.Error("the retry lost the backup")
	}
}

// A backup that cannot be kept stops install before it removes an obsolete
// file, too.
func TestBlockedBackupOfAnObsoleteFileStopsBeforeAnyChange(t *testing.T) {
	dir := t.TempDir()
	mustInstall(t, buildPlaced(t, dir, []string{"a", "b/c"}))
	backup := filepath.Join(dir, ".rhumb-backup")
	if err := os.Mkdir(backup, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(backup, "b")); err != nil {
		t.Fatal(err)
	}
	log, err := ctlRun(t, buildPlaced(t, dir, []string{"new"}), installEnv(t), "install", "--accept-external-storage")
	if err == nil || !strings.Contains(log, "cannot keep a backup of "+filepath.Join(dir, "b/c")) {
		t.Error(err, log)
	}
	if !exists(filepath.Join(dir, "a")) || !exists(filepath.Join(dir, "b/c")) || exists(filepath.Join(dir, "new")) {
		t.Error("partly installed", log)
	}
}

func TestUnreadableFileStopsBeforeAnyChange(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads any file")
	}
	dir, host := t.TempDir(), filepath.Join(t.TempDir(), "x")
	b := buildPlaced(t, dir, []string{"a", host})
	mustInstall(t, b)
	writeGoldenInput(t, filepath.Join(dir, "a"), []byte("edited"), 0600)
	if err := os.Chmod(host, 0); err != nil {
		t.Fatal(err)
	}
	log, err := ctlRun(t, b, installEnv(t), "install", "--accept-external-storage")
	if err == nil || !strings.Contains(log, "cannot keep a backup of "+host) || readString(t, filepath.Join(dir, "a")) != "edited" {
		t.Error("partly installed", err, log)
	}
}

// A host path that leads back into the instance's directory takes none of
// ctl's names there either.
func TestAbsolutePlacesTakeNoReservedName(t *testing.T) {
	const dir = "/srv/docker/app"
	for _, name := range []string{".rhumb-external/x", ".rhumb-backup/x", ".Rhumb-external/x", "ctl"} {
		src := t.TempDir()
		writeGoldenInput(t, filepath.Join(src, "fa"), []byte("x"), 0600)
		writeGoldenInput(t, filepath.Join(src, bundle.ManifestFile), []byte(placedManifest(dir, []string{dir + "/" + name})), 0600)
		if err := Build(src, filepath.Join(t.TempDir(), "b"), Options{}); err == nil || !strings.Contains(err.Error(), "own") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

// The interrupted install has already put a directory where the file was.
func TestInterruptedChangeToADirectoryCanBeRetried(t *testing.T) {
	dir := t.TempDir()
	mustInstall(t, buildPlaced(t, dir, []string{"a"}))
	b := buildPlaced(t, dir, []string{"a/b", "later"})
	later := filepath.Join(b, "files", "fb")
	if err := os.Rename(later, later+".away"); err != nil {
		t.Fatal(err)
	}
	if log, err := ctlRun(t, b, installEnv(t), "install", "--accept-external-storage"); err == nil || !exists(filepath.Join(dir, "a/b")) {
		t.Fatal("install did not stop after placing a/b", err, log)
	}
	if err := os.Rename(later+".away", later); err != nil {
		t.Fatal(err)
	}
	mustInstall(t, b)
	if !backupsOf(t, dir, "a")["x\n"] || !exists(filepath.Join(dir, "a/b")) || !exists(filepath.Join(dir, "later")) {
		t.Error("the retry lost a file")
	}
}
