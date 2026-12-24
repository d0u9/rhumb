package deploy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// --yes approves host changes without a terminal and in any position, only
// as an argument, and deletes data only together with --purge.
func TestCtl_YesApprovesHostChanges(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir, defs := t.TempDir(), t.TempDir()
	writeGoldenInput(t, filepath.Join(defs, "example-client.yaml"), []byte("binary: {name: app, path: /opt/example/app}\ncommand: [app]\nexpose: [app]\n"), 0600)
	if err := Build(defined(t, writeExport(t), defs), dir, Options{Platform: "darwin/arm64"}); err != nil {
		t.Fatal(err)
	}
	mockLaunchd(t, dir, home)
	// Keep the launchd stand-ins, and approve through the real function.
	ctl := filepath.Join(dir, "ctl")
	const stub = "confirm_changes() { [ ! -f \"$HOME/decline\" ]; }\n"
	if !strings.Contains(readString(t, ctl), stub) {
		t.Fatal("missing approval stub")
	}
	writeGoldenInput(t, ctl, []byte(strings.Replace(readString(t, ctl), stub, "", 1)), 0755)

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
		calls, err := run(step.args[0], false, step.args[1:]...)
		if (err == nil) != step.ok || exists(unit) != step.unit || exists(data) != step.data {
			t.Fatalf("%v: %v, unit %t, data %t: %s", step.args, err, exists(unit), exists(data), calls)
		}
	}
}
