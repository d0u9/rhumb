package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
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
echo "runtime: $RUNTIME" >> seen.txt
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
	cmd.Env = append(append(os.Environ(), "HOME="+testHome(t)), env...)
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
	// Every give hands a file to this same user, and so needs no root.
	env := asRoot(t, "COMPOSE="+fakeCompose(t, filepath.Dir(dir)), "PATH="+fakeDocker(t)+":"+os.Getenv("PATH"))
	calls := filepath.Join(filepath.Dir(dir), "calls")
	install := func(wantErr bool) string {
		t.Helper()
		os.Remove(calls)
		out, err := ctlRun(t, b, env, "install", "--accept-external-storage")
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
	if got := readString(t, filepath.Join(dir, "seen.txt")); got != "conf/a.conf\nconf/b.conf\nsetup.sh\nargs: \nruntime: docker\n" {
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
	if got := readString(t, filepath.Join(dir, "seen.txt")); got != "conf/a.conf\nargs: query x\nruntime: docker\n" {
		t.Errorf("ctl setup saw %q", got)
	}
	if !exists(filepath.Join(dir, ".rhumb-changed")) {
		t.Error("ctl setup cleared the list")
	}

	edit("conf/b.conf", "b3\n")
	install(false)
	if got := readString(t, filepath.Join(dir, "seen.txt")); got != "conf/a.conf\nconf/b.conf\nargs: \nruntime: docker\n" {
		t.Errorf("setup after a failed one saw %q", got)
	}
	if strings.Contains(readString(t, calls), "restart") {
		t.Error("a restart that succeeded was repeated")
	}
	if _, err := ctlRun(t, b, env, "setup"); err != nil {
		t.Fatal(err)
	}
	if got := readString(t, filepath.Join(dir, "seen.txt")); got != "args: \nruntime: docker\n" {
		t.Errorf("with nothing pending setup saw %q", got)
	}
}

func TestOwnedMountNeverElevatesUserScript(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "app")
	b := buildChangesBundle(t, dir, ", owner: \"1883:1883\"", "")
	if strings.Contains(readString(t, filepath.Join(b, "ctl")), "exec sudo") {
		t.Fatal("automatic elevation")
	}
	if os.Getuid() != 0 {
		out, err := ctlRun(t, b, nil, "install")
		if err == nil || !strings.Contains(out, "refusing automatic elevation") || exists(dir) {
			t.Fatalf("install: %v %s", err, out)
		}
	}
}

func TestBuild_NoEscalationWithoutOwner(t *testing.T) {
	b := buildChangesBundle(t, "/srv/docker/app", "", "")
	if ctl := readString(t, filepath.Join(b, "ctl")); strings.Contains(ctl, "exec sudo") || strings.Contains(ctl, "chown -R") {
		t.Error("ctl without an owned mount escalates or chowns")
	}
}

// A container that goes on running is told to read its files again. One that install
// started has read them, and may not take commands yet.
func TestCtl_ReloadsOnlyWhatWentOnRunning(t *testing.T) {
	for _, tc := range []struct {
		name, before, after string
		want                bool
	}{
		{"goes on", "running 0 a", "running 0 a", true},
		{"replaced", "running 0 a", "running 0 b", false},
		{"was stopped", "exited 1 a", "running 0 b", false},
		{"absent", "", "running 0 b", false},
		{"unknown", "?", "running 0 b", false},
	} {
		dir, bin := filepath.Join(t.TempDir(), "app"), t.TempDir()
		b := buildChangesBundle(t, dir, "", "  reload: [app, reload]\n")
		if tc.before != "" {
			writeGoldenInput(t, filepath.Join(filepath.Dir(dir), "container"), nil, 0o644)
		}
		calls := filepath.Join(filepath.Dir(dir), "calls")
		writeGoldenInput(t, filepath.Join(bin, "docker"), []byte(`#!/bin/sh
case "$*" in
*State*)
	if grep -q '^up' '`+calls+`'; then echo '`+tc.after+`'; elif [ '`+tc.before+`' != '?' ]; then echo '`+tc.before+`'; else exit 1; fi ;;
*SecurityOptions*) echo name=seccomp ;;
*Config.User*) echo 1000 ;;
esac
`), 0o755)
		out, err := ctlRun(t, b, []string{"COMPOSE=" + fakeCompose(t, filepath.Dir(dir)), "PATH=" + bin + ":" + os.Getenv("PATH")}, "install", "--yes")
		// A state the runtime does not tell fails the install: it may need the reload.
		if (err != nil) != (tc.before == "?") {
			t.Fatalf("%s: %v\n%s", tc.name, err, out)
		}
		if got := strings.Contains(readString(t, calls), "exec srv.app app reload"); got != tc.want {
			t.Errorf("%s: reloaded %v, want %v", tc.name, got, tc.want)
		}
		if !tc.want {
			continue
		}
		// An install that failed before the reload leaves it to start.
		writeGoldenInput(t, calls, nil, 0o644)
		if out, err := ctlRun(t, b, []string{"COMPOSE=" + fakeCompose(t, filepath.Dir(dir)), "PATH=" + bin + ":" + os.Getenv("PATH")}, "start", "--yes"); err != nil {
			t.Fatalf("start: %v\n%s", err, out)
		}
		if !strings.Contains(readString(t, calls), "exec srv.app app reload") {
			t.Error("start leaves a running container with its old files")
		}
	}
}

// While an install is unfinished only some files are new, so start leaves a running
// container as it is, and the next install has it read them.
func TestCtl_StartLeavesHalfInstalledFilesAlone(t *testing.T) {
	for extra, reread := range map[string]string{
		"  reload: [app, reload]\n":     "exec srv.app app reload",
		"  restart_on: [conf/a.conf]\n": "restart srv.app",
	} {
		root := t.TempDir()
		dir := filepath.Join(root, "app")
		b := buildChangesBundle(t, dir, "", extra)
		env := []string{"COMPOSE=" + fakeCompose(t, root), "PATH=" + fakeDocker(t) + ":" + os.Getenv("PATH")}
		run := func(verb string) (string, string) {
			t.Helper()
			writeGoldenInput(t, filepath.Join(root, "calls"), nil, 0o644)
			out, err := ctlRun(t, b, env, verb, "--yes")
			if err != nil {
				t.Fatalf("%s: %v\n%s", verb, err, out)
			}
			return out, readString(t, filepath.Join(root, "calls"))
		}
		run("install")
		marker := filepath.Join(dir, ".rhumb-restart-pending")
		writeGoldenInput(t, filepath.Join(dir, ".rhumb-placing"), []byte("conf/a.conf\n"), 0o600)
		writeGoldenInput(t, marker, nil, 0o600)
		if out, calls := run("start"); strings.Contains(calls, reread) || !strings.Contains(out, "did not finish") || !exists(marker) {
			t.Errorf("%s: start: marker %t, calls %s\n%s", reread, exists(marker), calls, out)
		}
		if out, calls := run("install"); !strings.Contains(calls, reread) || strings.Contains(out, "did not finish") {
			t.Errorf("%s: install: calls %s\n%s", reread, calls, out)
		}
	}
}

// An install that stops anywhere between the first file it changes and the last one
// says so, and has recorded a removal before it removes the file.
func TestCtl_UnfinishedInstallIsRecorded(t *testing.T) {
	for _, tc := range []struct{ name, program, arg string }{
		{"removing a file", "rm", "conf/b.conf"},
		{"copying the bundle", "cp", "compose.yaml"},
	} {
		root := t.TempDir()
		dir, bin, src := filepath.Join(root, "app"), t.TempDir(), t.TempDir()
		env := []string{"COMPOSE=" + fakeCompose(t, root), "PATH=" + bin + ":" + fakeDocker(t) + ":" + os.Getenv("PATH")}
		extra := "  restart_on: [conf/]\n"
		if out, err := ctlRun(t, buildChangesBundle(t, dir, "", extra), env, "install", "--yes"); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		// The next bundle no longer has b.conf.
		if err := os.MkdirAll(filepath.Join(src, "conf"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeGoldenInput(t, filepath.Join(src, "conf/a.conf"), []byte("a1\n"), 0o600)
		writeGoldenInput(t, filepath.Join(src, "setup.sh"), []byte(changesSetup), 0o600)
		var man []string
		for _, line := range strings.SplitAfter(changesManifest(dir, "")+extra, "\n") {
			if !strings.Contains(line, "b.conf") {
				man = append(man, line)
			}
		}
		writeGoldenInput(t, filepath.Join(src, bundle.ManifestFile), []byte(strings.Join(man, "")), 0o600)
		b := filepath.Join(t.TempDir(), "b")
		if err := Build(src, b, Options{}); err != nil {
			t.Fatal(err)
		}
		real, err := exec.LookPath(tc.program)
		if err != nil {
			t.Fatal(err)
		}
		writeGoldenInput(t, filepath.Join(bin, tc.program), []byte("#!/bin/sh\ncase \"$*\" in *"+tc.arg+"*) exit 1 ;; esac\nexec "+real+" \"$@\"\n"), 0o755)
		placing, marker := filepath.Join(dir, ".rhumb-placing"), filepath.Join(dir, ".rhumb-restart-pending")
		if out, err := ctlRun(t, b, env, "install", "--yes"); err == nil || !exists(placing) || !exists(marker) {
			t.Errorf("%s: %v, unfinished %t, restart pending %t\n%s", tc.name, err, exists(placing), exists(marker), out)
		}
		if err := os.Remove(filepath.Join(bin, tc.program)); err != nil {
			t.Fatal(err)
		}
		// A retry refused before it changes anything leaves the install unfinished.
		placed, aside := filepath.Join(dir, "conf/a.conf"), filepath.Join(root, "a.conf")
		if err := os.Rename(placed, aside); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(placed, 0o755); err != nil {
			t.Fatal(err)
		}
		writeGoldenInput(t, filepath.Join(placed, "mine"), nil, 0o600)
		if out, err := ctlRun(t, b, env, "install", "--yes"); err == nil || !strings.Contains(out, "cannot install over") || !exists(placing) {
			t.Errorf("%s: refused retry: %v, unfinished %t\n%s", tc.name, err, exists(placing), out)
		}
		if err := os.RemoveAll(placed); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(aside, placed); err != nil {
			t.Fatal(err)
		}
		writeGoldenInput(t, filepath.Join(root, "calls"), nil, 0o644)
		if out, err := ctlRun(t, b, env, "install", "--yes"); err != nil || exists(placing) || exists(marker) || !strings.Contains(readString(t, filepath.Join(root, "calls")), "restart srv.app") {
			t.Errorf("%s: retry: %v, unfinished %t, restart pending %t\n%s", tc.name, err, exists(placing), exists(marker), out)
		}
	}
}
