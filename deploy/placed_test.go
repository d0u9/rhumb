package deploy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
)

// placedManifest places files at the given paths: relative ones in the
// instance's directory, absolute ones on the machine. A writable mount
// holds data/.
func placedManifest(dir string, places []string) string {
	var b strings.Builder
	b.WriteString("schema: 1\nnode: home\ninstance: app-01\nservice: app\nruntime: docker\nfiles:\n")
	for i, p := range places {
		b.WriteString("  - {path: f" + string(rune('a'+i)) + ", place: " + p + ", mode: \"0644\"}\n")
	}
	b.WriteString("container:\n  dir: " + dir + "\n  name: srv.app\n  hostname: srv.app\n  image: example:1\n")
	b.WriteString("  mounts:\n    - {source: " + dir + "/data, target: /data, create: true}\n")
	return b.String()
}

func buildPlaced(t *testing.T, dir string, places []string) string {
	t.Helper()
	src := t.TempDir()
	for i := range places {
		os.WriteFile(filepath.Join(src, "f"+string(rune('a'+i))), []byte("x\n"), 0o600)
	}
	os.WriteFile(filepath.Join(src, bundle.ManifestFile), []byte(placedManifest(dir, places)), 0o600)
	dst := filepath.Join(t.TempDir(), "b")
	if err := Build(src, dst, Options{}); err != nil {
		t.Fatal(err)
	}
	return dst
}

func lexists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// A path an earlier install placed and this one does not is moved out of
// the way, in the instance's directory or on the machine; nothing ctl did
// not place is touched; the record is written only once placing succeeds,
// and the first install with no record removes nothing.
func TestCtl_RemovesWhatAnEarlierInstallPlaced(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "app")
	host := filepath.Join(root, "www")
	install := func(b string) string {
		t.Helper()
		out, err := ctlRun(t, b, []string{"COMPOSE=" + fakeCompose(t, root), "PATH=" + fakeDocker(t) + ":" + os.Getenv("PATH")}, "install", "--accept-external-storage")
		if err != nil {
			t.Fatalf("install: %v\n%s", err, out)
		}
		return out
	}

	first := []string{"app.env", "old/deep/x.conf", "old/keep/y.conf", "data/seed", host + "/index.html"}
	install(buildPlaced(t, dir, first))
	placed := readString(t, filepath.Join(dir, ".rhumb-placed"))
	for _, p := range first {
		if !strings.Contains(placed, p+"\n") {
			t.Errorf("record lacks %s:\n%s", p, placed)
		}
	}
	if info, _ := os.Stat(filepath.Join(dir, ".rhumb-placed")); info.Mode().Perm() != 0o600 {
		t.Errorf("record mode %v", info.Mode().Perm())
	}
	os.WriteFile(filepath.Join(dir, "old/keep/mine"), []byte("user\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "data/written"), []byte("program\n"), 0o644)

	out := install(buildPlaced(t, dir, []string{"conf/app.env", "data/seed"}))
	for _, rel := range []string{"app.env", "old/deep/x.conf", "old/keep/y.conf"} {
		if lexists(filepath.Join(dir, rel)) {
			t.Errorf("stale %s is left", rel)
		}
		if !lexists(filepath.Join(dir, ".rhumb-backup", rel)) {
			t.Errorf("stale %s is not in the backup directory", rel)
		}
		if !strings.Contains(out, "removed "+rel+"; a copy is in") {
			t.Errorf("not reported: %s\n%s", rel, out)
		}
	}
	if lexists(filepath.Join(dir, "old/deep")) {
		t.Error("an emptied directory is left")
	}
	for _, kept := range []string{"old/keep/mine", "data/written", "data/seed", "conf/app.env"} {
		if !lexists(filepath.Join(dir, kept)) {
			t.Errorf("%s is gone", kept)
		}
	}
	if !lexists(filepath.Join(host, "index.html")) || lexists(filepath.Join(host, "index.html.bak")) {
		t.Error("a stale external file must remain untouched")
	}

	// A failed install keeps the record it had.
	before := readString(t, filepath.Join(dir, ".rhumb-placed"))
	broken := buildPlaced(t, dir, []string{"conf/app.env", "data/seed", "new.conf"})
	os.Remove(filepath.Join(broken, "files", "fc"))
	if out, err := ctlRun(t, broken, []string{"COMPOSE=" + fakeCompose(t, root), "PATH=" + fakeDocker(t) + ":" + os.Getenv("PATH")}, "install", "--accept-external-storage"); err == nil {
		t.Fatalf("install with a missing file succeeded:\n%s", out)
	}
	if got := readString(t, filepath.Join(dir, ".rhumb-placed")); got != before {
		t.Errorf("a failed install rewrote the record:\n%s", got)
	}
}

func TestCtl_FirstRecordRemovesNothing(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "app")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "left.conf"), []byte("old\n"), 0o644)
	b := buildPlaced(t, dir, []string{"app.env"})
	if out, err := ctlRun(t, b, []string{"COMPOSE=" + fakeCompose(t, root), "PATH=" + fakeDocker(t) + ":" + os.Getenv("PATH")}, "install", "--accept-external-storage"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !lexists(filepath.Join(dir, "left.conf")) || !lexists(filepath.Join(dir, ".rhumb-placed")) {
		t.Error("the first install removed a file or wrote no record")
	}
}

func TestCtl_RefusesUnmanagedCollision(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "app")
	target := filepath.Join(dir, "mnt", "app.conf")
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("mine"), 0600); err != nil {
		t.Fatal(err)
	}
	b := buildPlaced(t, dir, []string{"mnt/app.conf"})
	out, err := ctlRun(t, b, []string{"COMPOSE=" + fakeCompose(t, root), "PATH=" + fakeDocker(t) + ":" + os.Getenv("PATH")}, "install", "--accept-external-storage")
	if err == nil || !strings.Contains(out, "untracked host path") || readString(t, target) != "mine" {
		t.Fatalf("install: %v %s", err, out)
	}
}
