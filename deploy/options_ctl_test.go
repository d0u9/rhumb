package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
)

// --yes approves host changes without a terminal and in any position, only
// as an argument, and deletes data only together with --purge.
func TestCtl_YesApprovesHostChanges(t *testing.T) {
	home := testHome(t)
	dir, defs := t.TempDir(), t.TempDir()
	writeGoldenInput(t, filepath.Join(defs, "example-client.yaml"), []byte("binary: {name: app, path: /opt/example/app}\ncommand: [app]\nexpose: [app]\n"), 0600)
	if err := Build(defined(t, writeExport(t), defs), dir, Options{Platform: "darwin/arm64"}); err != nil {
		t.Fatal(err)
	}
	shim, data := filepath.Join(home, ".local/bin/app"), filepath.Join(dir, "mnt/var/data")
	if err := os.MkdirAll(filepath.Dir(data), 0700); err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, data, []byte("state"), 0600)
	for _, step := range []struct {
		args       []string
		ok         bool
		shim, data bool
	}{
		{[]string{"link"}, false, false, true},
		{[]string{"link", "-y"}, true, true, true},
		{[]string{"uninstall", "--purge"}, false, true, true},
		{[]string{"uninstall", "--yes"}, true, false, true},
		{[]string{"uninstall", "--yes", "--purge"}, true, false, false},
	} {
		out, err := ctlRun(t, dir, []string{"HOME=" + home, "YES=--yes"}, step.args...)
		if (err == nil) != step.ok || exists(shim) != step.shim || exists(data) != step.data {
			t.Fatalf("%v: %v, shim %t, data %t: %s", step.args, err, exists(shim), exists(data), out)
		}
	}
}

// The systemd ctl approves through the same option, and keeps the data
// unless --purge stands anywhere after the verb.
func TestSystemdCtl_YesApprovesAndPurgeDeletes(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	run := systemdHarness(t, root, "example-path")
	// Keep the harness's fake host, and approve through the real function.
	script := filepath.Join(root, "ctl")
	before, rest, ok := strings.Cut(readString(t, script), "confirm_changes() {\n\t[ ! -e \"$DIR/decline\" ]")
	_, after, closed := strings.Cut(rest, "\n}\n")
	if !ok || !closed {
		t.Fatal("missing approval stub")
	}
	writeGoldenInput(t, script, []byte(before+after), 0700)

	unit, data := filepath.Join(root, "rhumb.node-1.example-path-01.service"), filepath.Join(root, "mnt/var/data")
	if err := os.MkdirAll(filepath.Dir(data), 0700); err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, data, []byte("state"), 0600)
	for _, step := range []struct {
		args       []string
		ok         bool
		unit, data bool
	}{
		{[]string{"install"}, false, false, true},
		{[]string{"install", "--yes"}, true, true, true},
		{[]string{"uninstall", "--purge"}, false, true, true},
		{[]string{"uninstall", "--yes"}, true, false, true},
		{[]string{"install", "-y"}, true, true, true},
		{[]string{"uninstall", "--yes", "--purge"}, true, false, false},
	} {
		calls, err := run(step.args[0], step.args[1:]...)
		if (err == nil) != step.ok || exists(unit) != step.unit || exists(data) != step.data {
			t.Fatalf("%v: %v, unit %t, data %t: %s", step.args, err, exists(unit), exists(data), calls)
		}
	}
}

// An option ctl does not know stops it before it acts, and --help only prints the
// commands, whatever the verb.
func TestCtl_RefusesWhatItDoesNotTake(t *testing.T) {
	for name, ctl := range oneCtlOfEach(t) {
		// Nothing past the options may run.
		head, _, ok := strings.Cut(ctl, "case ${1:-} in\nup) replaced up")
		if !ok {
			t.Fatalf("%s: no end of the options", name)
		}
		file := filepath.Join(t.TempDir(), "ctl")
		writeGoldenInput(t, file, []byte(head+"echo went on\n"), 0o700)
		for _, tc := range []struct {
			args string
			code int
			want string
		}{
			{"install --help", 0, "./ctl install"},
			{"uninstall --yes -h", 0, "./ctl install"},
			{"--help", 0, "./ctl install"},
			{"install --dry-run", 2, "ctl install does not take --dry-run"},
			{"uninstall --yes --purg", 2, "ctl uninstall does not take --purg"},
			{`stop a\cb`, 2, `ctl stop does not take a\cb. Nothing was changed.`},
			{"stop --pull", 2, "ctl stop does not take --pull"},
			{"status --purge", 2, "ctl status does not take --purge"},
			{"link --accept-takeover", 2, "ctl link does not take --accept-takeover"},
			{"install --purge", 2, "ctl install does not take --purge"},
			{"install --accept-anything", 2, "ctl install does not take --accept-anything"},
			{"uninstall --accept-takeover", 2, "ctl uninstall does not take --accept-takeover"},
			{"stop --yes", 0, "went on"},
			{"install --accept-external-storage --accept-takeover -y", 0, "went on"},
			{"stop now", 2, "ctl stop does not take now"},
			{"logs -f -n 5", 0, "went on"},
			{"logs -f x", 0, "went on"},
			{"logs --help", 0, "./ctl install"},
			{"bin download", 2, "ctl bin does not take download"},
		} {
			cmd := exec.Command("sh", append([]string{file}, strings.Fields(tc.args)...)...)
			cmd.Env = append(os.Environ(), "PATH="+scheduleTestPath(t))
			out, _ := cmd.CombinedOutput()
			if cmd.ProcessState.ExitCode() != tc.code || !strings.Contains(string(out), tc.want) || strings.Contains(string(out), "went on") != (tc.want == "went on") {
				t.Errorf("%s: %s: exit %d: %s", name, tc.args, cmd.ProcessState.ExitCode(), out)
			}
		}
	}
}

// A verb a container's ctl does not have prints the commands and runs nothing.
func TestContainerCtl_UnknownVerb(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "dns")
	b := buildRestartBundle(t, dir, false)
	calls := filepath.Join(filepath.Dir(dir), "calls")
	for _, verb := range []string{"help", "instal"} {
		out, err := ctlRun(t, b, []string{"COMPOSE=" + fakeCompose(t, filepath.Dir(dir)), "PATH=" + fakeDocker(t) + ":" + os.Getenv("PATH")}, verb)
		if err == nil || !strings.Contains(out, "./ctl install") || exists(calls) {
			t.Errorf("%s: %v: %s", verb, err, out)
		}
	}
}

// Only a ctl that has a verb with arguments of its own leaves them to it.
func TestCtl_OwnArguments(t *testing.T) {
	container := readString(t, filepath.Join(buildChangesBundle(t, filepath.Join(t.TempDir(), "app"), "", ""), "ctl"))
	host := oneCtlOfEach(t)["linux/amd64"]
	for ctl, want := range map[string]string{container: "setup", host: ""} {
		if !strings.Contains(ctl, "\nOWN_ARGUMENTS='"+want+"'\n") {
			t.Errorf("no ctl with OWN_ARGUMENTS %q", want)
		}
	}
	file := filepath.Join(t.TempDir(), "ctl")
	head, _, _ := strings.Cut(container, "case ${1:-} in\nup) replaced up")
	writeGoldenInput(t, file, []byte(head+"echo went on\n"), 0o700)
	for _, args := range [][]string{{"setup", "--help"}, {"setup", "query", "x"}} {
		if out, err := exec.Command("sh", append([]string{file}, args...)...).CombinedOutput(); err != nil || string(out) != "went on\n" {
			t.Errorf("%v: %v: %s", args, err, out)
		}
	}
}

// oneCtlOfEach builds a ctl of each kind.
func oneCtlOfEach(t *testing.T) map[string]string {
	t.Helper()
	ctls := map[string]string{"container": readString(t, filepath.Join(buildRestartBundle(t, filepath.Join(t.TempDir(), "dns"), false), "ctl"))}
	for _, platform := range []string{"linux/amd64", "darwin/arm64"} {
		ctls[platform] = goldenBuild(t, goldenDefs(t), goldenCase{service: "example-path", platform: platform})
	}
	return ctls
}

// Each kind of ctl refuses an option that only the other heeds.
func TestCtl_OptionsOfOneKind(t *testing.T) {
	for name, ctl := range oneCtlOfEach(t) {
		head, _, _ := strings.Cut(ctl, "case ${1:-} in\nup) replaced up")
		file := filepath.Join(t.TempDir(), "ctl")
		writeGoldenInput(t, file, []byte(head+"echo \"$PULL$PURGE$EMPTY$ACCEPT$TAKEOVER\"\n"), 0o700)
		for args, container := range map[string]bool{
			"install --pull": true, "install --accept-empty-data": true, "start --accept-empty-data": true, "restart --accept-takeover": true,
			"start --accept-external-storage": true, "uninstall --accept-external-storage": true, "uninstall --purge": false,
		} {
			verb, option, _ := strings.Cut(args, " ")
			cmd := exec.Command("sh", file, verb, option)
			cmd.Env = append(os.Environ(), "PATH="+scheduleTestPath(t))
			out, _ := cmd.CombinedOutput()
			want := option
			if container != (name == "container") {
				want = "does not take " + option
			}
			if !strings.Contains(string(out), want) || (cmd.ProcessState.ExitCode() == 0) != (want == option) {
				t.Errorf("%s: %s: exit %d: %s", name, args, cmd.ProcessState.ExitCode(), out)
			}
		}
	}
}

// With a compose file of the service's own ctl sees neither a data directory nor a
// container it could miss, so there is no loss to accept.
func TestCtl_OwnComposeHasNoLossToAccept(t *testing.T) {
	src, b := t.TempDir(), filepath.Join(t.TempDir(), "b")
	dir := filepath.Join(t.TempDir(), "app")
	writeGoldenInput(t, filepath.Join(src, "own.yaml"), []byte("services: {}\n"), 0o600)
	writeGoldenInput(t, filepath.Join(src, bundle.ManifestFile), []byte("schema: 1\nnode: host-a\ninstance: app-01\nservice: app\nruntime: docker\nfiles:\n  - {path: own.yaml, mode: \"0644\"}\ncontainer:\n  dir: "+dir+"\n  compose: own.yaml\n  compose_storage: {external: []}\n"), 0o600)
	if err := Build(src, b, Options{}); err != nil {
		t.Fatal(err)
	}
	out, err := ctlRun(t, b, []string{"PATH=" + fakeDocker(t) + ":" + os.Getenv("PATH")}, "install", "--accept-empty-data")
	if err == nil || !strings.Contains(out, "ctl install does not take --accept-empty-data") || exists(dir) {
		t.Errorf("%v: %s", err, out)
	}
}
