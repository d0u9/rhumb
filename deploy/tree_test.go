package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
)

// treeManifest is an instance whose files sit in directories: two in a
// read-only mount, one in a writable mount, a setup script in a directory of
// its own, and a data file at the top.
func treeManifest(dir string, files []string) string {
	var b strings.Builder
	b.WriteString("schema: 1\nnode: home\ninstance: app-01\nservice: app\nruntime: docker\nfiles:\n")
	for _, f := range files {
		mode := "0644"
		if strings.HasSuffix(f, ".sh") {
			mode = "0755"
		}
		b.WriteString("  - {path: " + f + ", place: " + f + ", mode: \"" + mode + "\"}\n")
	}
	b.WriteString("container:\n  dir: " + dir + "\n  name: srv.app\n  hostname: srv.app\n  image: example:1\n  mounts:\n")
	b.WriteString("    - {source: " + dir + "/conf, target: /etc/app, ro: true, create: true}\n")
	b.WriteString("    - {source: " + dir + "/data, target: /var/app, create: true}\n")
	b.WriteString("  setup: tools/setup.sh\n")
	return b.String()
}

func buildTreeBundle(t *testing.T, dir string, files map[string]string) string {
	t.Helper()
	src := t.TempDir()
	var names []string
	for name, body := range files {
		p := filepath.Join(src, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	if err := os.WriteFile(filepath.Join(src, bundle.ManifestFile), []byte(treeManifest(dir, names)), 0o600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "b")
	if err := Build(src, dst, Options{}); err != nil {
		t.Fatal(err)
	}
	return dst
}

func runCtl(t *testing.T, bundle string, args ...string) string {
	t.Helper()
	fake := filepath.Join(t.TempDir(), "compose")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", append([]string{filepath.Join(bundle, "ctl")}, args...)...)
	cmd.Env = append(os.Environ(), "COMPOSE="+fake, "PATH="+fakeDocker(t)+":"+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("ctl %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// fakeDocker is a directory holding a docker that answers what install
// asks of it, so no test needs a daemon.
func fakeDocker(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	if err := os.WriteFile(filepath.Join(d, "docker"), []byte("#!/bin/sh\necho '\"Subnet\": \"172.29.0.0/24\"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return d
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// A read-only mounted directory holds what the bundle holds: a file gone
// from the bundle, a stray and an old .bak leave it for the backup
// directory. A writable one is the program's too and keeps its files. A
// replaced file is kept in the backup directory, not beside itself.
func TestCtl_PrunesReadOnlyMountsAndBacksUpOutsideThem(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "app")
	first := buildTreeBundle(t, dir, map[string]string{
		"conf/a.yaml": "a1\n", "conf/sub/b.yaml": "b\n", "data/seed": "s\n",
		"tools/setup.sh": "echo \"setup $CONTAINER $*\"\n", "input.json": "{}\n",
	})
	runCtl(t, first, "install")
	for _, f := range []string{"conf/a.yaml", "conf/sub/b.yaml", "data/seed", "tools/setup.sh", "input.json"} {
		if !exists(filepath.Join(dir, f)) {
			t.Fatalf("install did not place %s", f)
		}
	}
	if info, _ := os.Stat(filepath.Join(dir, "tools/setup.sh")); info.Mode().Perm() != 0o755 {
		t.Errorf("setup.sh mode %v", info.Mode().Perm())
	}
	for _, f := range []string{"conf/stray", "conf/a.yaml.bak", "data/written"} {
		os.WriteFile(filepath.Join(dir, f), []byte("x\n"), 0o644)
	}
	if err := os.Symlink("/nonexistent", filepath.Join(dir, "conf/link")); err != nil {
		t.Fatal(err)
	}

	second := buildTreeBundle(t, dir, map[string]string{
		"conf/a.yaml": "a2\n", "data/seed": "s\n",
		"tools/setup.sh": "echo \"setup $CONTAINER $*\"\n", "input.json": "{}\n",
	})
	out := runCtl(t, second, "install")
	backup := filepath.Join(dir, ".rhumb-backup")
	if _, err := os.Lstat(filepath.Join(dir, "conf/link")); err == nil {
		t.Error("a stray link is still in the read-only mount")
	}
	if _, err := os.Lstat(filepath.Join(backup, "conf/link")); err != nil {
		t.Error("the stray link is not kept in the backup directory")
	}
	for _, f := range []string{"conf/sub/b.yaml", "conf/stray", "conf/a.yaml.bak"} {
		if exists(filepath.Join(dir, f)) {
			t.Errorf("%s is still in the read-only mount", f)
		}
		if !exists(filepath.Join(backup, f)) {
			t.Errorf("%s is not in the backup directory", f)
		}
		if !strings.Contains(out, "removed "+f) {
			t.Errorf("install does not report removing %s:\n%s", f, out)
		}
	}
	if exists(filepath.Join(dir, "conf/sub")) {
		t.Error("an emptied directory is left in the mount")
	}
	if !exists(filepath.Join(dir, "data/written")) {
		t.Error("a writable mount lost a file the program wrote")
	}
	if got, _ := os.ReadFile(filepath.Join(backup, "conf/a.yaml")); string(got) != "a1\n" {
		t.Errorf("the replaced a.yaml is not kept in the backup directory: %q", got)
	}
	if exists(filepath.Join(dir, "conf/a.yaml.bak")) {
		t.Error("a replaced file is kept beside itself, in the mount")
	}
	if info, _ := os.Stat(backup); info.Mode().Perm() != 0o700 {
		t.Errorf("backup directory mode %v", info.Mode().Perm())
	}

	if got := runCtl(t, second, "setup", "query", "x y"); !strings.Contains(got, "setup srv.app query x y") {
		t.Errorf("ctl setup: %q", got)
	}
}

// A bundle without a read-only mount carries no prune at all, and an
// output under a name ctl keeps for itself is refused.
func TestBuild_PruneOnlyWithReadOnlyMountsAndReservedNames(t *testing.T) {
	ctl, _ := os.ReadFile(filepath.Join(buildRestartBundle(t, "/srv/docker/dns", false), "ctl"))
	if strings.Contains(string(ctl), "prune") {
		t.Error("ctl prunes a bundle with no read-only mount of its own")
	}

	src := t.TempDir()
	os.WriteFile(filepath.Join(src, ".rhumb-x"), []byte("x"), 0o600)
	os.WriteFile(filepath.Join(src, bundle.ManifestFile), []byte(treeManifest("/srv/docker/app", []string{".rhumb-x"})), 0o600)
	if err := Build(src, filepath.Join(t.TempDir(), "b"), Options{}); err == nil || !strings.Contains(err.Error(), "ctl's own") {
		t.Fatalf("err = %v", err)
	}
}
