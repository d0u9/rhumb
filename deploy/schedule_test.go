package deploy

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
)

func TestScheduleRefusals(t *testing.T) {
	for _, tc := range []struct{ name, platform, schedule, more, want string }{
		{"catch up at login", "darwin/arm64", "{every: 15m, catch_up: true}", "", "catch_up is not supported by launchd bundles"},
		{"hooks", "linux/amd64", "{every: 15m}", "hooks:\n  start: [/bin/sh]\n", "hooks and schedule exclude each other"},
		{"stop hook", "darwin/arm64", "{every: 15m}", "hooks:\n  stop: [/bin/sh]\n", "hooks and schedule exclude each other"},
		{"no interval", "linux/amd64", "{every: 7m}", "", "does not divide a day"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defs := t.TempDir()
			body := "binary: {name: sh, path: /bin/sh}\ncommand: [/bin/sh]\nschedule: " + tc.schedule + "\n" + tc.more
			writeGoldenInput(t, filepath.Join(defs, "example-schedule.yaml"), []byte(body), 0o600)
			c := goldenCase{service: "example-schedule", platform: tc.platform}
			src := defined(t, goldenSrc(t, c), defs)
			m, err := bundle.Read(src)
			if err != nil {
				t.Fatal(err)
			}
			opt := goldenOptions(c)
			buildErr := Build(src, filepath.Join(t.TempDir(), "bundle"), opt)
			describeErr := Describe(m, opt).Err
			if buildErr == nil || !strings.Contains(buildErr.Error(), tc.want) || fmt.Sprint(buildErr) != fmt.Sprint(describeErr) {
				t.Fatalf("Build=%v; Describe=%v; want %q", buildErr, describeErr, tc.want)
			}
		})
	}
}

// Stub only commands used by ctl initialization. No host manager is invoked.
func scheduleTestPath(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeGoldenInput(t, filepath.Join(dir, "stat"), []byte("#!/bin/sh\necho alice\n"), 0o700)
	writeGoldenInput(t, filepath.Join(dir, "getent"), []byte("#!/bin/sh\necho 'alice:x:1001:1001::/nonexistent:/bin/sh'\n"), 0o700)
	return dir + string(os.PathListSeparator) + os.Getenv("PATH")
}

func TestHostCtlUsage(t *testing.T) {
	for _, c := range []goldenCase{
		{service: "example-path", platform: "linux/amd64"},
		{service: "example-schedule", platform: "linux/amd64"},
		{service: "example-path", platform: "darwin/arm64"},
	} {
		t.Run(c.name(), func(t *testing.T) {
			ctl := goldenBuild(t, goldenDefs(t), c)
			file := filepath.Join(t.TempDir(), "ctl")
			writeGoldenInput(t, file, []byte(ctl), 0o700)
			cmd := exec.Command("sh", file, "unknown-verb")
			cmd.Env = append(os.Environ(), "PATH="+scheduleTestPath(t))
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err := cmd.Run()
			out := stderr.Bytes()
			if stdout.Len() != 0 {
				t.Fatalf("usage wrote stdout: %q", stdout.String())
			}
			if e, ok := err.(*exec.ExitError); !ok || e.ExitCode() != 2 {
				t.Fatalf("usage: %v, %s", err, out)
			}
			scheduled := c.service == "example-schedule"
			var want strings.Builder
			for _, line := range strings.Split(ctl, "\n")[1:] {
				if strings.HasPrefix(line, "# The bundle may") {
					break
				}
				want.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "#"), " ") + "\n")
			}
			if string(out) != want.String() {
				t.Fatalf("usage=%q, want %q", out, want.String())
			}
			if strings.Contains(string(out), "set -eu") || strings.Contains(string(out), "The bundle may") || strings.Contains(string(out), "trigger") != scheduled {
				t.Fatalf("wrong usage: %s", out)
			}
		})
	}
}

func systemdHarness(t *testing.T, root, service string) func(string, ...string) (string, error) {
	t.Helper()
	return systemdHarnessOf(t, root, goldenBuild(t, goldenDefs(t), goldenCase{service: service, platform: "linux/amd64"}))
}

func systemdHarnessOf(t *testing.T, root, ctl string) func(string, ...string) (string, error) {
	t.Helper()
	prefix, verbs, ok := strings.Cut(ctl, "case \"${1:-}\" in\n")
	if !ok {
		t.Fatal("missing verb dispatch")
	}
	// The home check runs once the harness has set DIR.
	prefix = strings.TrimSuffix(prefix, "check_home\n")
	prefix = strings.ReplaceAll(prefix, "/etc/systemd/system", root)
	prefix = strings.ReplaceAll(prefix, systemdRun, root)
	prefix = strings.Replace(prefix, "$(uname -m)", "x86_64", 1)
	verbs = strings.ReplaceAll(verbs, "/etc/systemd/system", root)
	// All writes are inside the temporary root; side-effecting helpers and
	// host commands record calls instead of installing or starting anything.
	harness := prefix + "\nDIR=" + shQuote(root) + "\n" + `
ROOT="$DIR/mnt"
MARK="# rhumb-bundle: $DIR"
SHIMS="$DIR/shims"
confirm_changes() {
	[ ! -e "$DIR/decline" ] || exit 1
	if [ -e "$DIR/change" ]; then : >"$DIR/changed"; fi
}
file_meta() { ` + real("stat") + ` -c '%u:%g:%a' "$1" 2>/dev/null || ` + real("stat") + ` -f '%u:%g:%Lp' "$1"; }
` + digestShell + `
chown() { :; }
check_files() { :; }
record() { printf '%s\n' "$*" >>"$DIR/calls"; }
as_root() { record as_root; }
requires() { record requires; }
copy_in() { record copy_in; }
prepare_binary() { record prepare_binary; }
stage_binary() { record stage_binary; }
publish_binary() { record publish_binary; }
self_signed() { record self_signed; }
notice() { record notice; }
unlink_shims() { record unlink_shims; }
install() { mkdir -p "$ROOT/var"; }
# A unit is on when the link boot follows is there, or after enable and start.
systemctl() {
	for unit; do :; done
	on="$DIR/state/$unit"
	mkdir -p "$DIR/state"
	link="$DIR/multi-user.target.wants/$unit"
	enabled=disabled active=inactive
	if [ -e "$link" ] || [ -e "$on.enabled" ]; then enabled=enabled; fi
	if [ -e "$link" ] || [ -e "$on.active" ]; then active=active; fi
	case $1 in
	show)
		if [ -e "$DIR/changed" ]; then enabled=disabled active=active; fi
		if [ -e "$DIR/dies" ]; then active=failed; fi
		if [ -e "$DIR/$unit" ] || [ -e "$DIR/changed" ]; then
			printf 'LoadState=loaded\nUnitFileState=%s\nActiveState=%s\nMainPID=1\nExecMainCode=%s\nExecMainStatus=3\n' "$enabled" "$active" "$(cat "$DIR/dies" 2>/dev/null)"
		else
			printf 'LoadState=not-found\nUnitFileState=\nActiveState=inactive\n'
		fi
		return ;;
	is-enabled) [ "$enabled" = enabled ]; return ;;
	is-active) [ "$active" = active ]; return ;;
	enable) : >"$on.enabled" ;;
	start | restart) : >"$on.active" ;;
	stop) rm -f "$on.active" ;;
	disable) rm -f "$on.enabled" "$link"; [ "$2" != --now ] || rm -f "$on.active" ;;
	esac
	record "systemctl $*"
}
journalctl() { record "journalctl $*"; }
` + "\ncheck_home\ncase \"${1:-}\" in\n" + verbs
	script := filepath.Join(root, "ctl")
	writeGoldenInput(t, script, []byte(harness), 0o700)
	return func(verb string, options ...string) (string, error) {
		t.Helper()
		if err := os.Remove(filepath.Join(root, "calls")); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		cmd := exec.Command("sh", append([]string{script, verb}, options...)...)
		cmd.Env = append(os.Environ(), "PATH="+scheduleTestPath(t), "TEST_CALLS="+filepath.Join(root, "calls"))
		out, err := cmd.CombinedOutput()
		if len(out) > 0 {
			t.Logf("ctl %s: %s", verb, out)
		}
		calls, _ := os.ReadFile(filepath.Join(root, "calls"))
		return string(calls), err
	}
}

func TestScheduledCtlUnitsAndVerbs(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	run := systemdHarness(t, root, "example-schedule")
	label := "rhumb.node-1.example-schedule-01"
	service := filepath.Join(root, label+".service")
	timer := filepath.Join(root, label+".timer")
	wants := filepath.Join(root, "multi-user.target.wants")
	if err := os.MkdirAll(wants, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(service, filepath.Join(wants, label+".service")); err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, service, []byte("old resident unit"), 0600)
	calls, err := run("install")
	wantCalls := "as_root\nrequires\nprepare_binary\nstage_binary\ncopy_in\npublish_binary\nself_signed\nsystemctl disable --now " + label + ".service\nsystemctl daemon-reload\nsystemctl enable " + label + ".timer\nsystemctl restart " + label + ".timer\nsystemctl --no-pager list-timers " + label + ".timer\nnotice\n"
	if err != nil || calls != wantCalls {
		t.Fatalf("install: %v\n%s\nwant:\n%s", err, calls, wantCalls)
	}
	unit := readString(t, service)
	if !strings.Contains(unit, "Type=oneshot\n") || strings.Contains(unit, "Restart=") || strings.Contains(unit, "RestartSec=") || strings.Contains(unit, "[Install]") {
		t.Fatalf("wrong service unit: %s", unit)
	}
	wantTimer := "# Written by " + root + "/ctl. Do not edit: rebuild the bundle.\n# rhumb-bundle: " + root + "\n[Unit]\nDescription=example-schedule node-1/example-schedule-01\n\n[Timer]\nOnCalendar=*-*-* *:00:00\nOnCalendar=*-*-* *:15:00\nOnCalendar=*-*-* *:30:00\nOnCalendar=*-*-* *:45:00\nPersistent=false\nAccuracySec=1s\nUnit=" + label + ".service\n\n[Install]\nWantedBy=timers.target\n"
	if got := readString(t, timer); got != wantTimer {
		t.Fatalf("timer=%s\nwant=%s", got, wantTimer)
	}
	for _, tc := range []struct{ verb, want string }{
		{"restart", "as_root\nsystemctl enable " + label + ".timer\nsystemctl restart " + label + ".timer\nnotice\n"},
		{"stop", "as_root\nsystemctl disable --now " + label + ".timer\nsystemctl stop " + label + ".service\n"},
		{"start", "as_root\nsystemctl enable " + label + ".timer\nsystemctl start " + label + ".timer\nnotice\n"},
		{"trigger", "as_root\nsystemctl start " + label + ".service\n"},
		{"status", "systemctl --no-pager status " + label + ".timer " + label + ".service\nnotice\n"},
		// The run that trigger started is ended by hand, which is no failure.
		{"stop", "as_root\nsystemctl disable --now " + label + ".timer\nsystemctl stop " + label + ".service\nsystemctl reset-failed " + label + ".service\n"},
		{"uninstall", "as_root\nsystemctl disable --now " + label + ".timer\nsystemctl clean --what=state " + label + ".timer\nsystemctl stop " + label + ".service\nsystemctl daemon-reload\nsystemctl enable " + label + ".service\nsystemctl start " + label + ".service\nunlink_shims\n"},
		// Again, with no managed units left: nothing to disable or stop, no failure.
		{"uninstall", "as_root\nunlink_shims\n"},
	} {
		calls, err := run(tc.verb)
		if err != nil || calls != tc.want {
			t.Fatalf("%s: %v\n%s\nwant:\n%s", tc.verb, err, calls, tc.want)
		}
	}
	if got := readString(t, service); got != "old resident unit" {
		t.Fatalf("restored %q", got)
	}
	if _, err := os.Stat(timer); !os.IsNotExist(err) {
		t.Fatalf("timer remains: %v", err)
	}
}

// No run begins while an install changes its files, and one that fails half way
// leaves the schedule on.
func TestSystemd_AnInstallPausesTheSchedule(t *testing.T) {
	root, run := systemdModeHarness(t, "example-schedule", "")
	const label = "rhumb.node-1.example-schedule-01"
	if calls, err := run("install"); err != nil || strings.Contains(calls, "systemctl stop") {
		t.Fatalf("the first install: %v %s", err, calls)
	}
	if calls, err := run("install"); err != nil || !strings.Contains(calls, "prepare_binary\nsystemctl stop "+label+".timer\nstage_binary\ncopy_in\n") {
		t.Errorf("a second install: %v %s", err, calls)
	}
	// A run in progress is not the resident service an install would replace.
	writeGoldenInput(t, filepath.Join(root, "state", label+".service.active"), nil, 0o600)
	if calls, err := run("install"); err != nil || strings.Contains(calls, label+".service\n") {
		t.Errorf("an install during a run: %v %s", err, calls)
	}
	ctl := filepath.Join(root, "ctl")
	text := strings.Replace(readString(t, ctl), "copy_in() { record copy_in; }", "copy_in() { record copy_in; exit 1; }", 1)
	// The harness replaces the preparation that sets the trap.
	text = strings.Replace(text, "prepare_binary() { record prepare_binary; }", "prepare_binary() { record prepare_binary; binary_cleanup; }", 1)
	writeGoldenInput(t, ctl, []byte(text), 0o700)
	if calls, err := run("install"); err == nil || !strings.HasSuffix(calls, "copy_in\nsystemctl start "+label+".timer\n") {
		t.Errorf("an install that fails: %v %s", err, calls)
	}
}

// A bundle that keeps the program running does not go over one on a schedule,
// whose timer would go on starting it.
func TestSystemd_KeepsRunningOnlyAfterTheScheduleIsUninstalled(t *testing.T) {
	root, run := systemdModeHarness(t, "example-path", "schedule: {every: 1h, catch_up: true}\n")
	if calls, err := run("install"); err != nil {
		t.Fatalf("%v %s", err, calls)
	}
	if timer := readString(t, filepath.Join(root, "rhumb.node-1.example-path-01.timer")); !strings.Contains(timer, "Persistent=true\n") {
		t.Errorf("no run is caught up: %s", timer)
	}
	resident := systemdHarness(t, root, "example-path")
	if calls, err := resident("install"); err == nil || strings.Contains(calls, "systemctl") || strings.Contains(calls, "copy_in") {
		t.Errorf("installed over a schedule: %v %s", err, calls)
	}
}

func TestSystemdDeclineAndChangedPlan(t *testing.T) {
	for _, cause := range []string{"decline", "change"} {
		t.Run(cause, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			run := systemdHarness(t, root, "example-path")
			writeGoldenInput(t, filepath.Join(root, cause), nil, 0600)
			calls, err := run("install")
			if err == nil || strings.Contains(calls, "prepare_binary") || strings.Contains(calls, "systemctl") {
				t.Fatalf("changed host: %v %s", err, calls)
			}
		})
	}
}

func TestSystemdPreservesUnmanagedAndEditedUnits(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	run := systemdHarness(t, root, "example-path")
	unit := filepath.Join(root, "rhumb.node-1.example-path-01.service")
	other := filepath.Join(root, "other")
	writeGoldenInput(t, other, []byte("other service"), 0600)
	if err := os.Symlink(other, unit); err != nil {
		t.Fatal(err)
	}
	if calls, err := run("install"); err == nil || strings.Contains(calls, "systemctl") {
		t.Fatalf("followed unit link: %v %s", err, calls)
	}
	if err := os.Remove(unit); err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, unit, []byte("pre-existing unit"), 0600)
	if calls, err := run("uninstall"); err != nil || strings.Contains(calls, "systemctl") || readString(t, unit) != "pre-existing unit" {
		t.Fatalf("removed unmanaged unit: %v %s", err, calls)
	}
	if calls, err := run("install"); err != nil {
		t.Fatalf("install: %v %s", err, calls)
	}
	writeGoldenInput(t, unit, []byte("edited unit"), 0600)
	for _, verb := range []string{"start", "stop", "restart", "uninstall"} {
		if calls, err := run(verb); err == nil || strings.Contains(calls, "systemctl") || readString(t, unit) != "edited unit" {
			t.Fatalf("changed operator edit on %s: %v %s", verb, err, calls)
		}
	}
}
