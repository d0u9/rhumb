package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
)

// changesManifest is an instance with two files in a read-only mount, a
// setup script that writes what CHANGED lists to seen.txt and fails while
// fail-setup exists, and extra container lines.
func changesManifest(dir, extra string) string {
	return `schema: 1
node: home
instance: app-01
service: app
runtime: docker
files:
  - {path: conf/a.conf, place: conf/a.conf, mode: "0644"}
  - {path: conf/b.conf, place: conf/b.conf, mode: "0644"}
  - {path: setup.sh, place: setup.sh, mode: "0755"}
container:
  dir: ` + dir + `
  name: srv.app
  hostname: srv.app
  image: example:1
  mounts:
    - {source: ` + dir + `/conf, target: /etc/app, ro: true, create: true` + extra + `}
  setup: setup.sh
`
}

const changesSetup = `[ ! -f fail-setup ] || exit 1
cat "$CHANGED" > seen.txt
echo "args: $*" >> seen.txt
`

func buildChangesBundle(t *testing.T, dir, mountExtra, containerExtra string) string {
	t.Helper()
	src := t.TempDir()
	for name, body := range map[string]string{"conf/a.conf": "a1\n", "conf/b.conf": "b1\n", "setup.sh": changesSetup} {
		p := filepath.Join(src, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(body), 0o600)
	}
	man := changesManifest(dir, mountExtra) + containerExtra
	os.WriteFile(filepath.Join(src, bundle.ManifestFile), []byte(man), 0o600)
	dst := filepath.Join(t.TempDir(), "b")
	if err := Build(src, dst, Options{}); err != nil {
		t.Fatal(err)
	}
	return dst
}

// fakeCompose records its calls in dir/calls; ps answers once up has run.
func fakeCompose(t *testing.T, dir string) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), "compose")
	os.WriteFile(f, []byte(`#!/bin/sh
shift 4
echo "$*" >> '`+dir+`/calls'
case $1 in
ps) [ ! -f '`+dir+`/container' ] || echo id ;;
up) touch '`+dir+`/container' ;;
esac
exit 0
`), 0o755)
	return f
}

func ctlRun(t *testing.T, bundle string, env []string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("sh", append([]string{filepath.Join(bundle, "ctl")}, args...)...)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func readString(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Install prints what it changed; setup reads every change since it last
// succeeded, so a failed setup loses none; ./ctl setup reads them too and
// clears nothing; restart_on restarts only for the outputs it names.
func TestCtl_ChangedListAndRestartOn(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "app")
	b := buildChangesBundle(t, dir, "", "  restart_on: [conf/a.conf]\n")
	// SUDO_UID as this user runs every give, which hands a file to this
	// same user and so needs no root.
	env := []string{"COMPOSE=" + fakeCompose(t, filepath.Dir(dir)), "PATH=" + fakeDocker(t) + ":" + os.Getenv("PATH"),
		"SUDO_UID=" + strconv.Itoa(os.Getuid()), "SUDO_GID=" + strconv.Itoa(os.Getgid())}
	calls := filepath.Join(filepath.Dir(dir), "calls")
	install := func(wantErr bool) string {
		t.Helper()
		os.Remove(calls)
		out, err := ctlRun(t, b, env, "install")
		if (err != nil) != wantErr {
			t.Fatalf("install: %v\n%s", err, out)
		}
		return out
	}
	edit := func(name, body string) {
		os.WriteFile(filepath.Join(b, "files", name), []byte(body), 0o600)
	}

	out := install(false)
	if !strings.Contains(out, "changed conf/a.conf") || !strings.Contains(out, "changed setup.sh") {
		t.Errorf("first install does not report its files:\n%s", out)
	}
	if got := readString(t, filepath.Join(dir, "seen.txt")); got != "conf/a.conf\nconf/b.conf\nsetup.sh\nargs: \n" {
		t.Errorf("first setup saw %q", got)
	}
	if exists(filepath.Join(dir, ".rhumb-changed")) {
		t.Error("the list outlives a setup that succeeded")
	}
	if strings.Contains(readString(t, calls), "restart") {
		t.Error("a new container was restarted")
	}

	edit("conf/b.conf", "b2\n")
	install(false)
	if strings.Contains(readString(t, calls), "restart") {
		t.Error("restarted for an output restart_on does not name")
	}

	edit("conf/a.conf", "a2\n")
	os.WriteFile(filepath.Join(dir, "fail-setup"), nil, 0o600)
	install(true)
	if !strings.Contains(readString(t, calls), "restart srv.app") {
		t.Error("not restarted for an output restart_on names")
	}
	if got := readString(t, filepath.Join(dir, ".rhumb-changed")); got != "conf/a.conf\n" {
		t.Errorf("after a failed setup the list holds %q", got)
	}
	os.Remove(filepath.Join(dir, "fail-setup"))

	if _, err := ctlRun(t, b, env, "setup", "query", "x"); err != nil {
		t.Fatal(err)
	}
	if got := readString(t, filepath.Join(dir, "seen.txt")); got != "conf/a.conf\nargs: query x\n" {
		t.Errorf("ctl setup saw %q", got)
	}
	if !exists(filepath.Join(dir, ".rhumb-changed")) {
		t.Error("ctl setup cleared the list")
	}

	edit("conf/b.conf", "b3\n")
	install(false)
	if got := readString(t, filepath.Join(dir, "seen.txt")); got != "conf/a.conf\nconf/b.conf\nargs: \n" {
		t.Errorf("setup after a failed one saw %q", got)
	}
	if strings.Contains(readString(t, calls), "restart") {
		t.Error("a restart that succeeded was repeated")
	}
	if _, err := ctlRun(t, b, env, "setup"); err != nil {
		t.Fatal(err)
	}
	if got := readString(t, filepath.Join(dir, "seen.txt")); got != "args: \n" {
		t.Errorf("with nothing pending setup saw %q", got)
	}
}

// fakeSudo is a directory whose sudo records its arguments and exits with
// code.
func fakeSudo(t *testing.T, log, code string) string {
	t.Helper()
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "sudo"), []byte("#!/bin/sh\necho \"$*\" > '"+log+"'\nexit "+code+"\n"), 0o755)
	return d
}

// A mount with an owner makes install say why it needs root, before it
// does anything, and run itself again through sudo; a sudo that fails
// leaves nothing done.
func TestCtl_OwnerEscalatesFirstAndSaysWhy(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("run as root: install would not escalate")
	}
	dir := filepath.Join(t.TempDir(), "app")
	b := buildChangesBundle(t, dir, ", owner: \"1883:1883\"", "")
	ctl := readString(t, filepath.Join(b, "ctl"))
	if !strings.Contains(ctl, "chown -R '1883:1883' '"+dir+"/conf'") {
		t.Errorf("ctl does not own the mount:\n%s", ctl)
	}
	for _, code := range []string{"0", "1"} {
		log := filepath.Join(t.TempDir(), "sudo.log")
		out, err := ctlRun(t, b, []string{"COMPOSE=my compose", "PATH=" + fakeSudo(t, log, code) + ":" + os.Getenv("PATH")}, "install")
		if (err != nil) != (code != "0") {
			t.Fatalf("sudo exiting %s: err %v\n%s", code, err, out)
		}
		want := "install needs root: these mounts must be owned by the program's user in the container\n" +
			"  conf -> /etc/app  owner 1883:1883\n" +
			"running: sudo " + filepath.Join(b, "ctl") + " install\n"
		if out != want {
			t.Errorf("sudo exiting %s: output\n%s\nwant\n%s", code, out, want)
		}
		if got := readString(t, log); got != "env COMPOSE=my compose "+filepath.Join(b, "ctl")+" install\n" {
			t.Errorf("sudo called with %q", got)
		}
		if exists(dir) {
			t.Fatalf("sudo exiting %s: install wrote %s before it had root", code, dir)
		}
	}

	bare := t.TempDir()
	for _, tool := range []string{"id", "dirname"} {
		p, err := exec.LookPath(tool)
		if err != nil {
			t.Fatal(err)
		}
		os.Symlink(p, filepath.Join(bare, tool))
	}
	out, err := ctlRun(t, b, []string{"PATH=" + bare}, "install")
	if err == nil || !strings.Contains(out, "sudo is not available") || exists(dir) {
		t.Errorf("without sudo: err %v, exists %t\n%s", err, exists(dir), out)
	}
}

func TestBuild_NoEscalationWithoutOwner(t *testing.T) {
	b := buildChangesBundle(t, "/srv/docker/app", "", "")
	if ctl := readString(t, filepath.Join(b, "ctl")); strings.Contains(ctl, "exec sudo") || strings.Contains(ctl, "chown -R") {
		t.Error("ctl without an owned mount escalates or chowns")
	}
}
