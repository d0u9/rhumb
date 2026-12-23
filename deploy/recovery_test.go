package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func installEnv(t *testing.T) []string {
	t.Helper()
	return []string{"COMPOSE=" + fakeCompose(t, t.TempDir()), "PATH=" + fakeDocker(t) + ":" + os.Getenv("PATH")}
}

func TestBuildKeepsFilesOfADirectoryThatIsNotABundle(t *testing.T) {
	dst := t.TempDir()
	file := filepath.Join(dst, "compose.yaml")
	writeGoldenInput(t, file, []byte("mine"), 0600)
	if err := Build(writeDockerExport(t), dst, Options{}); err == nil || readString(t, file) != "mine" {
		t.Fatalf("replaced a foreign file: %v", err)
	}
}

func TestInterruptedInstallCanBeRetried(t *testing.T) {
	dir := t.TempDir()
	b := buildPlaced(t, dir, []string{"a/one", "b/two"})
	missing := filepath.Join(b, "files", "fb")
	if err := os.Rename(missing, missing+".away"); err != nil {
		t.Fatal(err)
	}
	if log, err := ctlRun(t, b, installEnv(t), "install", "--accept-external-storage"); err == nil {
		t.Fatal("installed a missing file", log)
	}
	if err := os.Rename(missing+".away", missing); err != nil {
		t.Fatal(err)
	}
	if log, err := ctlRun(t, b, installEnv(t), "install", "--accept-external-storage"); err != nil {
		t.Fatal(err, log)
	}
	if exists(filepath.Join(dir, ".rhumb-placing")) {
		t.Fatal("finished install left its progress record")
	}
}

func TestBlockedBackupStopsBeforeAnyChange(t *testing.T) {
	dir, host := t.TempDir(), filepath.Join(t.TempDir(), "x")
	b := buildPlaced(t, dir, []string{"a", host})
	if log, err := ctlRun(t, b, installEnv(t), "install", "--accept-external-storage"); err != nil {
		t.Fatal(err, log)
	}
	for _, file := range []string{filepath.Join(dir, "a"), host} {
		writeGoldenInput(t, file, []byte("edited"), 0600)
	}
	backup, outside := filepath.Join(dir, ".rhumb-backup"), t.TempDir()
	refused := func(why string) {
		t.Helper()
		log, err := ctlRun(t, b, installEnv(t), "install", "--accept-external-storage")
		if err == nil || !strings.Contains(log, "cannot keep a backup of ") {
			t.Fatal(why, err, log)
		}
		if readString(t, filepath.Join(dir, "a")) != "edited" || readString(t, host) != "edited" {
			t.Fatal("partly installed", why, log)
		}
	}
	for _, link := range []string{".rhumb-external", ".previous/.rhumb-external"} {
		link = filepath.Join(backup, link)
		if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, link); err != nil {
			t.Fatal(err)
		}
		refused("a link at " + link)
		if err := os.Remove(link); err != nil {
			t.Fatal(err)
		}
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Fatal("written through a link", entries, err)
	}
	if os.Getuid() == 0 {
		return // root writes any directory
	}
	closed := filepath.Join(backup, ".rhumb-external")
	if err := os.Mkdir(closed, 0500); err != nil {
		t.Fatal(err)
	}
	refused("a directory that cannot be written")
	if err := os.Remove(closed); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(backup, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(backup, 0700) })
	refused("a backup directory that cannot be written")
}

func TestNestedMountDirectoriesAreReadable(t *testing.T) {
	dir := t.TempDir()
	b := buildPlaced(t, dir, []string{"mnt/etc/sub/app"})
	if log, err := ctlRun(t, b, installEnv(t), "install", "--accept-external-storage"); err != nil {
		t.Fatal(err, log)
	}
	for path, want := range map[string]os.FileMode{"mnt": 0700, "mnt/etc/sub": 0755} {
		if info, err := os.Stat(filepath.Join(dir, path)); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v %v", path, info.Mode(), err)
		}
	}
}

func TestMissingDataDirectoryNeedsConsent(t *testing.T) {
	dir := t.TempDir()
	b := buildPlaced(t, dir, []string{"a"})
	if log, err := ctlRun(t, b, installEnv(t), "install", "--accept-external-storage"); err != nil {
		t.Fatal(err, log)
	}
	if err := os.Remove(filepath.Join(dir, "data")); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"install"}, {"install", "--yes"}, {"up", "--yes"}, {"install", "--accept-external-storage"}, {"install", "--yes", "--accept-takeover"}} {
		log, err := ctlRun(t, b, installEnv(t), args...)
		if err == nil || !strings.Contains(log, "starts empty") || !strings.Contains(log, "--accept-empty-data") || exists(filepath.Join(dir, "data")) {
			t.Fatal("started without its data", args, err, log)
		}
	}
	if log, err := ctlRun(t, b, installEnv(t), "install", "--yes", "--accept-empty-data"); err != nil || !exists(filepath.Join(dir, "data")) {
		t.Fatal(err, log)
	}
	if log, err := ctlRun(t, b, installEnv(t), "install", "--yes"); err != nil {
		t.Fatal("asked again with the data directory there", err, log)
	}
}

func TestTakingOverAnotherInstanceNeedsConsent(t *testing.T) {
	dir := t.TempDir()
	b := buildPlaced(t, dir, []string{"a"})
	if log, err := ctlRun(t, b, installEnv(t), "install", "--yes"); err != nil {
		t.Fatal(err, log)
	}
	// The directory now says it belongs to another instance.
	ctl := filepath.Join(dir, "ctl")
	lines := strings.SplitN(readString(t, ctl), "\n", 3)
	lines[1] = "# ctl for node-1/other (srv), written by rhumb."
	other := strings.Join(lines, "\n")
	writeGoldenInput(t, ctl, []byte(other), 0755)
	for _, args := range [][]string{{"install"}, {"install", "--yes"}, {"install", "--yes", "--accept-empty-data"}} {
		log, err := ctlRun(t, b, installEnv(t), args...)
		if err == nil || !strings.Contains(log, "node-1/other") || !strings.Contains(log, "--accept-takeover") || readString(t, ctl) != other {
			t.Fatal(args, err, log)
		}
	}
	if log, err := ctlRun(t, b, installEnv(t), "install", "--yes", "--accept-takeover"); err != nil || readString(t, ctl) == other {
		t.Fatal(err, log)
	}
}

func TestLinkAboveInstanceIsAllowed(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "real"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	b := buildPlaced(t, filepath.Join(root, "link", "app"), []string{"a"})
	if log, err := ctlRun(t, b, installEnv(t), "install", "--accept-external-storage"); err != nil {
		t.Fatal(err, log)
	}
}

// runPrefix runs a systemd ctl up to a marker, then the given shell lines.
func runPrefix(t *testing.T, root, marker, tail string) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "b")
	if err := Build(goldenSrc(t, goldenCase{service: "example-apt"}), dst, Options{Platform: "linux/amd64", Services: goldenDefs(t), InstallRoot: root}); err != nil {
		t.Fatal(err)
	}
	prefix, _, ok := strings.Cut(readString(t, filepath.Join(dst, "ctl")), marker)
	if !ok {
		t.Fatalf("ctl lacks %q", marker)
	}
	file := filepath.Join(dst, "probe")
	writeGoldenInput(t, file, []byte(prefix+tail), 0700)
	bin := t.TempDir()
	writeGoldenInput(t, filepath.Join(bin, "stat"), []byte("#!/bin/sh\necho alice\n"), 0755)
	writeGoldenInput(t, filepath.Join(bin, "id"), []byte("#!/bin/sh\necho staff\n"), 0755)
	writeGoldenInput(t, filepath.Join(bin, "getent"), []byte("#!/bin/sh\necho x:x:1:1::/home/x:/bin/sh\n"), 0755)
	cmd := exec.Command("sh", file)
	cmd.Env = append(os.Environ(), "SUDO_USER=bob", "PATH="+bin+":"+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestInstalledServiceKeepsItsUser(t *testing.T) {
	root := t.TempDir()
	const tail = "\necho \"$OWNER\"\n"
	if got := runPrefix(t, root, "\nSHIMS=", tail); got != "bob" {
		t.Fatalf("first install runs as %q", got)
	}
	if err := os.MkdirAll(filepath.Join(root, "example-apt", "mnt", "var"), 0700); err != nil {
		t.Fatal(err)
	}
	if got := runPrefix(t, root, "\nSHIMS=", tail); got != "alice" {
		t.Fatalf("installed service changed user to %q", got)
	}
}

func TestCrashedServiceAcceptsChanges(t *testing.T) {
	for state, want := range map[string]string{"failed": "inactive", "activating": "active"} {
		tail := "\nsystemctl() { printf 'LoadState=loaded\\nUnitFileState=enabled\\nActiveState=" + state + "\\n'; }\nunit_state x.service\n"
		if got := runPrefix(t, t.TempDir(), "\nprevious_state() (", tail); got != "enabled "+want {
			t.Errorf("%s: %q", state, got)
		}
	}
}

func TestGCRestoresWhatALostBundleReplaced(t *testing.T) {
	for _, original := range []string{"", "original"} {
		home, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defs, dir := t.TempDir(), filepath.Join(home, "app")
		writeGoldenInput(t, filepath.Join(defs, "example-client.yaml"), []byte("binary: {name: app, path: /opt/example/app}\ncommand: [app]\nexpose: [app]\n"), 0600)
		if err := Build(writeExport(t), dir, Options{Services: defs, Platform: "darwin/arm64"}); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(home, ".local/bin/app")
		if original != "" {
			if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
				t.Fatal(err)
			}
			writeGoldenInput(t, file, []byte(original), 0700)
		}
		mockLaunchd(t, dir, home)("link", true)
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		left, err := Leftovers(home, "", "")
		if err != nil || len(left) != 1 {
			t.Fatal(left, err)
		}
		installed := readString(t, file)
		writeGoldenInput(t, file, []byte(installed+"# edited\n"), 0755)
		if left[0].Remove() == nil {
			t.Fatal("removed an edited file")
		}
		writeGoldenInput(t, file, []byte(installed), 0755)
		if err := left[0].Remove(); err != nil {
			t.Fatal(err)
		}
		if exists(file) != (original != "") || original != "" && readString(t, file) != original {
			t.Fatal("original not restored")
		}
	}
}

// A container without its instance's directory means that directory was lost,
// such as with an unmounted disk; without the container it is a first install.
func TestLostInstanceDirectoryNeedsConsent(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "app")
	b := storageBundle(t, root, dir)
	bin := t.TempDir()
	writeGoldenInput(t, filepath.Join(bin, "docker"), []byte("#!/bin/sh\ncase \"$1 $2\" in\n\"image inspect\") ;;\n\"container ls\") echo \"$NAME\" ;;\n\"container inspect\") ;;\n*) exit 1 ;;\nesac\n"), 0755)
	run := func(container string, args ...string) (string, error) {
		return ctlRun(t, b, []string{"NAME=" + container, "COMPOSE=" + fakeCompose(t, root), "PATH=" + bin + ":" + os.Getenv("PATH")}, args...)
	}
	if log, err := run("srv.app-other", "install", "--yes"); err != nil {
		t.Fatal("first install refused", err, log)
	}
	if log, err := run("srv.app", "install", "--yes"); err != nil {
		t.Fatal("update refused", err, log)
	}
	if err := os.Rename(dir, filepath.Join(root, "away")); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"install"}, {"install", "--yes"}, {"up", "--yes"}} {
		log, err := run("srv.app", args...)
		if err == nil || !strings.Contains(log, "Is its disk mounted?") || !strings.Contains(log, "--accept-empty-data") || exists(dir) {
			t.Fatal("started without its directory", args, err, log)
		}
	}
	if log, err := run("srv.app", "install", "--yes", "--accept-empty-data"); err != nil {
		t.Fatal(err, log)
	}
}
