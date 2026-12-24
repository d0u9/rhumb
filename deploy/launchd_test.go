package deploy

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/hostprogram"
	"github.com/d0u9/rhumb/internal/schedule"
)

const clientLabel = "rhumb.laptop.laptop-sea-01-ss-example-server-json-browser"

// launchdBundle is a launchd bundle of the example client, whose manifest has
// more at its end, and a function that runs its ctl on the fake launchd.
func launchdBundle(t *testing.T, more string) (dst string, run func(wantOK bool, args ...string) string) {
	t.Helper()
	src, dst := writeExport(t), t.TempDir()
	manifest := filepath.Join(src, bundle.ManifestFile)
	writeGoldenInput(t, manifest, []byte(readString(t, manifest)+more), 0o600)
	if err := Build(defined(t, src, testDefs), dst, Options{Platform: "darwin/arm64", Binary: "/bin/sh"}); err != nil {
		t.Fatal(err)
	}
	return dst, func(wantOK bool, args ...string) string {
		t.Helper()
		out, err := ctlRun(t, dst, nil, args...)
		if (err == nil) != wantOK {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		return out
	}
}

// launchdCalls is what ctl has asked of launchd since the last call of it.
func launchdCalls(t *testing.T) string {
	t.Helper()
	file := filepath.Join(testHome(t), "calls")
	data, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(data), clientLabel, "label")
}

// Install starts the program, now and at every login. A stop holds through the
// next login, by launchd's own memory of it, until a start.
func TestLaunchd_StartsAtLoginUntilStopped(t *testing.T) {
	dst, run := launchdBundle(t, "")
	agent := filepath.Join(testHome(t), agentDir, clientLabel+".plist")
	run(false, "install")
	if exists(agent) || launchdCalls(t) != "" {
		t.Fatal("registered without approval")
	}
	for _, step := range []struct{ verb, calls, status string }{
		{"install", "enable label\nbootstrap label.plist\n", "running; starts at login\n"},
		{"install", "bootout label\nenable label\nbootstrap label.plist\n", "running; starts at login\n"},
		{"stop", "disable label\nbootout label\n", "stopped; does not start at login until ./ctl start\n"},
		{"stop", "disable label\n", "stopped; does not start at login until ./ctl start\n"},
		{"start", "enable label\nbootstrap label.plist\n", "running; starts at login\n"},
		{"start", "enable label\n", "running; starts at login\n"},
		{"restart", "bootout label\nenable label\nbootstrap label.plist\n", "running; starts at login\n"},
		{"stop", "disable label\nbootout label\n", "stopped; does not start at login until ./ctl start\n"},
		{"uninstall", "enable label\n", "not installed\n"},
	} {
		run(true, step.verb, "--yes")
		if got := launchdCalls(t); got != step.calls {
			t.Errorf("%s called\n%swant\n%s", step.verb, got, step.calls)
		}
		if got := run(true, "status"); !strings.HasPrefix(got, step.status) {
			t.Errorf("status after %s: %q, want %q", step.verb, got, step.status)
		}
	}
	if exists(agent) || exists(filepath.Join(dst, clientLabel+".plist")) {
		t.Error("uninstall left a plist")
	}
	if out := run(false, "start"); !strings.Contains(out, "run ./ctl install") {
		t.Errorf("start without install: %s", out)
	}
}

// A program started by hand has no login item, and an install starts it only
// when it ran.
func TestLaunchd_Manual(t *testing.T) {
	dst, run := launchdBundle(t, "start: manual\nrestart: on-failure\nstop_timeout: 45s\n")
	run(true, "install", "--yes")
	if calls := launchdCalls(t); calls != "" {
		t.Errorf("install called\n%s", calls)
	}
	session := filepath.Join(dst, clientLabel+".plist")
	plist := readString(t, session)
	for _, want := range []string{"<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>", "<key>ExitTimeOut</key><integer>45</integer>"} {
		if !strings.Contains(plist, want) {
			t.Errorf("plist lacks %s", want)
		}
	}
	if exists(filepath.Join(testHome(t), agentDir)) {
		t.Error("a login item")
	}
	if got := run(true, "status"); got != "stopped; starts only by ./ctl start\n" {
		t.Errorf("status %q", got)
	}
	run(true, "start")
	run(true, "install", "--yes")
	run(true, "stop")
	if got := launchdCalls(t); got != "enable label\nbootstrap label.plist\nbootout label\nenable label\nbootstrap label.plist\nbootout label\n" {
		t.Errorf("calls\n%s", got)
	}
}

// launchd goes on knowing a job whose program ended. Start runs that again, and
// an install by hand does not.
func TestLaunchd_StartsAProgramThatEnded(t *testing.T) {
	_, run := launchdBundle(t, "start: manual\nrestart: never\n")
	run(true, "install", "--yes")
	writeGoldenInput(t, filepath.Join(testHome(t), "job"), []byte("\tstate = not running\n\tlast exit code = 0\n"), 0o600)
	run(true, "start")
	launchdCalls(t)
	run(true, "start")
	if got := launchdCalls(t); got != "bootout label\nenable label\nbootstrap label.plist\n" {
		t.Errorf("the second start called\n%s", got)
	}
	run(true, "install", "--yes")
	if got := launchdCalls(t); got != "bootout label\n" {
		t.Errorf("install called\n%s", got)
	}
}

// bootout may call it an error that the program is still stopping. What counts
// is that it is gone.
func TestLaunchd_WaitsForASlowStop(t *testing.T) {
	_, run := launchdBundle(t, "")
	run(true, "install", "--yes")
	writeGoldenInput(t, filepath.Join(testHome(t), "slow"), nil, 0o600)
	launchdCalls(t)
	run(true, "restart")
	if got := launchdCalls(t); got != "bootout label\nenable label\nbootstrap label.plist\n" {
		t.Errorf("restart called\n%s", got)
	}
}

// An install that cannot place its files leaves the service running.
func TestLaunchd_FailedInstallStopsNothing(t *testing.T) {
	root := t.TempDir()
	src, dir := writeExport(t), filepath.Join(root, "app")
	manifest := filepath.Join(src, bundle.ManifestFile)
	writeGoldenInput(t, manifest, []byte(readString(t, manifest)+"dir: "+dir+"\n"), 0o600)
	install := func(name string) (string, error) {
		b := filepath.Join(root, name)
		if err := Build(defined(t, src, testDefs), b, Options{Platform: "darwin/arm64", Binary: "/bin/sh"}); err != nil {
			t.Fatal(err)
		}
		return ctlRun(t, b, nil, "install", "--yes")
	}
	if out, err := install("first"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	launchdCalls(t)
	writeGoldenInput(t, filepath.Join(src, "config.json"), []byte("{}"), 0o600)
	mnt := filepath.Join(dir, "mnt")
	if err := os.Chmod(mnt, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(mnt, 0o700)
	if out, err := install("second"); err == nil {
		t.Skipf("this user writes a read-only directory: %s", out)
	}
	if got := launchdCalls(t); got != "" {
		t.Errorf("called\n%s", got)
	}
}

// Going from one start to the other moves the plist and leaves none behind.
func TestLaunchd_StartChanges(t *testing.T) {
	src, dst := writeExport(t), t.TempDir()
	manifest := filepath.Join(src, bundle.ManifestFile)
	plain := readString(t, manifest)
	agent, session := filepath.Join(testHome(t), agentDir, clientLabel+".plist"), filepath.Join(dst, clientLabel+".plist")
	for _, start := range []string{"login", "manual", "login"} {
		writeGoldenInput(t, manifest, []byte(plain+"start: "+start+"\nrestart: never\n"), 0o600)
		if err := Build(defined(t, src, testDefs), dst, Options{Platform: "darwin/arm64", Binary: "/bin/sh"}); err != nil {
			t.Fatal(err)
		}
		if out, err := ctlRun(t, dst, nil, "install", "--yes"); err != nil {
			t.Fatalf("%s: %v\n%s", start, err, out)
		}
		if exists(agent) != (start == "login") || exists(session) != (start == "manual") {
			t.Errorf("%s: login item %t, beside ctl %t", start, exists(agent), exists(session))
		}
		// It ran, so it runs with the new files.
		if out, _ := ctlRun(t, dst, nil, "status"); !strings.HasPrefix(out, "running; ") {
			t.Errorf("%s: %s", start, out)
		}
	}
}

func TestLaunchdRestoresForeignFilesAndRejectsEdits(t *testing.T) {
	_, run := launchdBundle(t, "")
	agent := filepath.Join(testHome(t), agentDir, clientLabel+".plist")
	if err := os.MkdirAll(filepath.Dir(agent), 0755); err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, agent, []byte("original agent"), 0600)
	run(false, "install")
	if readString(t, agent) != "original agent" {
		t.Fatal("replaced without approval")
	}
	run(true, "install", "--yes")
	run(true, "stop")
	run(true, "uninstall", "--yes")
	if readString(t, agent) != "original agent" {
		t.Fatal("not restored")
	}
	run(true, "install", "--yes")
	writeGoldenInput(t, agent, []byte("local edit"), 0600)
	launchdCalls(t)
	for _, action := range []string{"start", "stop", "restart", "install", "uninstall"} {
		run(false, action, "--yes")
		if readString(t, agent) != "local edit" || launchdCalls(t) != "" {
			t.Errorf("%s changed something", action)
		}
	}
}

func TestLaunchdRejectsSymlinkBeforeStopping(t *testing.T) {
	dst, run := launchdBundle(t, "")
	run(true, "install", "--yes")
	launchdCalls(t)
	if err := os.Symlink(dst, filepath.Join(dst, "mnt", "var", "log", "out.log")); err != nil {
		t.Fatal(err)
	}
	run(false, "install", "--yes")
	if calls := launchdCalls(t); calls != "" {
		t.Fatalf("called before checking log links: %s", calls)
	}
}

// A program that ends at once is reported with its last lines, and what is
// installed stays.
func TestLaunchd_ReportsAProgramThatDoesNotStayUp(t *testing.T) {
	for _, tc := range []struct{ name, more, job, want string }{
		{"always", "", "\tstate = spawn scheduled\n\tlast exit code = 1\n", "the program does not stay up"},
		{"always, without an error", "", "\tstate = spawn scheduled\n\tlast exit code = 0\n", "the program does not stay up"},
		{"never", "restart: never\n", "\tstate = not running\n\tlast exit code = 78: EX_CONFIG\n", "the program does not stay up"},
		{"killed", "restart: never\n", "\tstate = not running\n\tlast terminating signal = Killed: 9\n", "the program does not stay up"},
		{"killed for its memory", "restart: never\n", "\tstate = not running\n\tlast exit reason = JETSAM_REASON_MEMORY_IDLE_EXIT\n", "the program does not stay up"},
		{"never, without an error", "restart: never\n", "\tstate = not running\n\tlast exit code = 0\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dst, run := launchdBundle(t, tc.more)
			writeGoldenInput(t, filepath.Join(testHome(t), "job"), []byte(tc.job), 0o600)
			log := filepath.Join(dst, "mnt", "var", "log")
			if err := os.MkdirAll(log, 0o700); err != nil {
				t.Fatal(err)
			}
			writeGoldenInput(t, filepath.Join(log, "err.log"), []byte("example: bad setting\n"), 0o600)
			out := run(tc.want == "", "install", "--yes")
			if tc.want != "" && (!strings.Contains(out, tc.want) || !strings.Contains(out, "example: bad setting")) {
				t.Errorf("got %s", out)
			}
			if !exists(filepath.Join(testHome(t), agentDir, clientLabel+".plist")) {
				t.Error("not installed")
			}
		})
	}
}

// launchd runs ctl launch, which reads the environment files, runs the hooks
// around the program and hands it the signal to stop.
func TestLaunchd_LaunchRunsHooksAndReadsTheEnvironment(t *testing.T) {
	src, defs, dst := writeExport(t), t.TempDir(), t.TempDir()
	manifest := filepath.Join(src, bundle.ManifestFile)
	writeGoldenInput(t, manifest, []byte(readString(t, manifest)+"stop_timeout: 5s\n"), 0o600)
	writeGoldenInput(t, filepath.Join(src, "app.env"), []byte("KEY=a $b\n"), 0o600)
	text := strings.Replace(readString(t, manifest), "files:\n", "files:\n  - path: app.env\n", 1)
	writeGoldenInput(t, manifest, []byte(text), 0o600)
	writeGoldenInput(t, filepath.Join(defs, "example-client.yaml"), []byte(`binary: {name: app, path: /bin/sh}
command: [/bin/sh, "{bin}/../nothing"]
env_files: [app.env]
hooks: {start: ["{conf}/bin/hook", up], stop: ["{conf}/bin/hook", down]}
`), 0o600)
	if err := os.Mkdir(filepath.Join(defs, "example-client"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, filepath.Join(defs, "example-client", "hook"), []byte("#!/bin/sh\necho \"$1 $KEY\" >>\"$HOME/trace\"\n"), 0o700)
	writeGoldenInput(t, filepath.Join(defs, "example-client", "app"), []byte("#!/bin/sh\necho \"run $KEY\" >>\"$HOME/trace\"\ntrap 'echo stopped >>\"$HOME/trace\"; exit 3' TERM\ni=0; while [ $i -lt 600 ]; do /bin/sleep 0.05; i=$((i + 1)); done\n"), 0o700)
	def := filepath.Join(defs, "example-client.yaml")
	writeGoldenInput(t, def, []byte(strings.Replace(readString(t, def), `"{bin}/../nothing"`, `"{conf}/bin/app"`, 1)), 0o600)
	if err := Build(defined(t, src, defs), dst, Options{Platform: "darwin/arm64"}); err != nil {
		t.Fatal(err)
	}
	if out, err := ctlRun(t, dst, nil, "install", "--yes"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	plist := readString(t, filepath.Join(testHome(t), agentDir, clientLabel+".plist"))
	if !strings.Contains(plist, "<string>/bin/sh</string>\n\t\t<string>"+dst+"/ctl</string>\n\t\t<string>launch</string>") && !strings.Contains(plist, "/ctl</string>\n\t\t<string>launch</string>") {
		t.Errorf("launchd does not run ctl launch:\n%s", plist)
	}
	if strings.Contains(plist, "a $b") {
		t.Error("the plist holds a value of the environment file")
	}
	home := filepath.Join(dst, "mnt", "var")
	// One that does not pass the signal on would wait for ever.
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", filepath.Join(dst, "ctl"), "launch")
	cmd.Env = append(os.Environ(), "HOME="+home)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(home, "trace")
	for range 200 {
		if data, _ := os.ReadFile(log); strings.Contains(string(data), "run") {
			break
		}
		_ = exec.Command("/bin/sleep", "0.05").Run()
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	// An interrupt reaches the program too, which ignores it as a background
	// child does; the one launchd sends is TERM.
	if err := exec.Command("kill", "-TERM", strconv.Itoa(cmd.Process.Pid)).Run(); err != nil {
		t.Fatal(err)
	}
	err := cmd.Wait()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 3 {
		t.Errorf("exit %v, want the program's own", err)
	}
	if got := readString(t, log); got != "up a $b\nrun a $b\nstopped\ndown a $b\n" {
		t.Errorf("got\n%s", got)
	}
}

func TestLaunchdRejectsPackages(t *testing.T) {
	svc := hostprogram.Service{Program: hostprogram.Program{Packages: map[string]hostprogram.SystemPackage{"demo": {}}}}
	if err := (launchdManager{}).check(bundle.Manifest{}, svc, "darwin"); err == nil || !strings.Contains(err.Error(), "packages") {
		t.Fatal(err)
	}
}

// A bundle rebuilt for another tool leaves the plist alone on link; install
// writes it with the new key.
func TestLaunchdPlistKeyFollowsTheToolWhenWritten(t *testing.T) {
	dst, src := t.TempDir(), writeExport(t)
	plist := filepath.Join(testHome(t), agentDir, clientLabel+".plist")
	run := func(tool string, args ...string) {
		t.Helper()
		if err := Build(defined(t, src, testDefs), dst, Options{Platform: "darwin/arm64", Binary: "/bin/sh", Tool: tool}); err != nil {
			t.Fatal(err)
		}
		if out, err := ctlRun(t, dst, nil, append(args, "--yes")...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	run("rhumb", "install")
	old := readString(t, plist)
	if !strings.Contains(old, "<key>RhumbBundle</key>") {
		t.Fatalf("first plist:\n%s", old)
	}
	run("example", "link")
	if readString(t, plist) != old {
		t.Fatal("link changed the plist")
	}
	run("example", "install")
	if now := readString(t, plist); now != strings.Replace(old, "RhumbBundle", "ExampleBundle", 1) {
		t.Fatalf("plist:\n%s", now)
	}
}

// On a schedule launchd starts the program at its times and not as it loads the
// job. What is on stays on, and a run in progress is not cut short by an install.
func TestLaunchd_Schedule(t *testing.T) {
	_, run := launchdBundle(t, "schedule: {at: [\"15:00\", \"03:30\"], weekdays: [sun, thu]}\n")
	home := testHome(t)
	job := filepath.Join(home, "job")
	idle := []byte("\tstate = not running\n\tlast exit code = 0\n")
	writeGoldenInput(t, job, idle, 0o600)
	for _, step := range []struct{ verb, calls, status string }{
		{"install", "enable label\nbootstrap label.plist\n", "schedule on, at 15:00, 03:30 on sun, thu; starts at login\n"},
		{"start", "", "schedule on, "},
		{"restart", "", "schedule on, "},
		{"trigger", "kickstart label\n", "schedule on, "},
		{"stop", "disable label\nbootout label\n", "schedule paused, at 15:00, 03:30 on sun, thu; does not start at login until ./ctl start\n"},
		{"start", "enable label\nbootstrap label.plist\n", "schedule on, "},
		{"install", "bootout label\nenable label\nbootstrap label.plist\n", "schedule on, "},
	} {
		run(true, step.verb, "--yes")
		if got := launchdCalls(t); got != step.calls {
			t.Errorf("%s called\n%swant\n%s", step.verb, got, step.calls)
		}
		if got := run(true, "status"); !strings.HasPrefix(got, step.status) {
			t.Errorf("status after %s: %q, want %q", step.verb, got, step.status)
		}
	}
	plist := readString(t, filepath.Join(home, agentDir, clientLabel+".plist"))
	const day = "\t\t<dict><key>Weekday</key><integer>%d</integer><key>Hour</key><integer>%d</integer><key>Minute</key><integer>%d</integer></dict>\n"
	want := "\t<key>StartCalendarInterval</key>\n\t<array>\n" + fmt.Sprintf(day+day+day+day, 0, 3, 30, 0, 15, 0, 4, 3, 30, 4, 15, 0) + "\t</array>\n"
	if !strings.Contains(plist, want) || strings.Contains(plist, "RunAtLoad") || strings.Contains(plist, "KeepAlive") {
		t.Errorf("plist\n%s\nwant\n%s", plist, want)
	}

	writeGoldenInput(t, job, []byte("\tstate = not running\n\tlast exit code = 3\n"), 0o600)
	if got := run(false, "trigger"); !strings.Contains(got, "the run failed with exit code 3") {
		t.Errorf("trigger of a program that fails: %s", got)
	}
	if got := run(true, "status"); !strings.Contains(got, "the last run failed with exit code 3\n") {
		t.Errorf("status: %s", got)
	}
	writeGoldenInput(t, job, []byte("\tstate = spawn scheduled\n\tlast exit code = 0\n"), 0o600)
	if got := run(true, "status"); !strings.Contains(got, "a run is in progress\n") {
		t.Errorf("status of a run held back: %s", got)
	}
	writeGoldenInput(t, job, []byte("\tstate = not running\n\tlast exit code = 3\n"), 0o600)
	writeGoldenInput(t, filepath.Join(home, "gone"), nil, 0o600)
	if got := run(false, "trigger"); !strings.Contains(got, "the schedule was stopped, and the run with it") {
		t.Errorf("trigger of a run that is stopped: %s", got)
	}
	if err := os.Remove(filepath.Join(home, "gone")); err != nil {
		t.Fatal(err)
	}
	run(true, "start")
	// Held back at first, it is waited for, and one that never starts is no success.
	writeGoldenInput(t, filepath.Join(home, "hold"), nil, 0o600)
	if got := run(false, "trigger"); !strings.Contains(got, "the run failed with exit code 3") {
		t.Errorf("trigger of a run held back: %s", got)
	}
	writeGoldenInput(t, filepath.Join(home, "never"), nil, 0o600)
	if err := os.Remove(filepath.Join(home, "hold")); err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, job, idle, 0o600)
	if got := run(false, "trigger"); !strings.Contains(got, "launchd has not started the run") {
		t.Errorf("trigger of a run that does not start: %s", got)
	}
	if err := os.Remove(job); err != nil { // running
		t.Fatal(err)
	}
	launchdCalls(t)
	if got := run(false, "install", "--yes"); !strings.Contains(got, "an install would end that run") || launchdCalls(t) != "" {
		t.Errorf("install during a run: %s", got)
	}
	if got := run(true, "status"); !strings.Contains(got, "a run is in progress\n") {
		t.Errorf("status during a run: %s", got)
	}
	run(true, "stop")
	launchdCalls(t)
	if got := run(false, "trigger"); !strings.Contains(got, "run ./ctl start first") || launchdCalls(t) != "" {
		t.Errorf("trigger while paused: %s", got)
	}
}

func TestCalendars(t *testing.T) {
	for _, tc := range []struct {
		schedule         schedule.Schedule
		systemd, launchd []string
	}{
		{schedule.Schedule{Every: "30m"},
			[]string{"*-*-* *:00:00", "*-*-* *:30:00"},
			[]string{"<dict><key>Minute</key><integer>0</integer></dict>", "<dict><key>Minute</key><integer>30</integer></dict>"}},
		{schedule.Schedule{At: schedule.Times{"03:05"}, Monthdays: []int{31, 1}},
			[]string{"*-*-31,1 03:05:00"},
			[]string{"<dict><key>Day</key><integer>31</integer><key>Hour</key><integer>3</integer><key>Minute</key><integer>5</integer></dict>",
				"<dict><key>Day</key><integer>1</integer><key>Hour</key><integer>3</integer><key>Minute</key><integer>5</integer></dict>"}},
		{schedule.Schedule{Every: "1h", Weekdays: []string{"sat", "sun"}},
			[]string{"Sun,Sat *-*-* *:00:00"},
			[]string{"<dict><key>Weekday</key><integer>0</integer><key>Minute</key><integer>0</integer></dict>",
				"<dict><key>Weekday</key><integer>6</integer><key>Minute</key><integer>0</integer></dict>"}},
	} {
		if got := systemdCalendar(&tc.schedule); !slices.Equal(got, tc.systemd) {
			t.Errorf("%s: systemd %q", &tc.schedule, got)
		}
		if got := launchdCalendar(&tc.schedule); !slices.Equal(got, tc.launchd) {
			t.Errorf("%s: launchd %q", &tc.schedule, got)
		}
	}
}

// An install that fails half way leaves the schedule as it was: on.
func TestLaunchd_AFailedInstallResumesTheSchedule(t *testing.T) {
	dst, run := launchdBundle(t, "schedule: {every: 6h}\n")
	writeGoldenInput(t, filepath.Join(testHome(t), "job"), []byte("\tstate = not running\n\tlast exit code = 0\n"), 0o600)
	run(true, "install", "--yes")
	launchdCalls(t)
	ctl := filepath.Join(dst, "ctl")
	writeGoldenInput(t, ctl, []byte(strings.Replace(readString(t, ctl), "\ncheck_home\n", "\npublish_binary() { echo files >>\"$HOME/calls\"; exit 1; }\ncheck_home\n", 1)), 0o755)
	run(false, "install", "--yes")
	if got := launchdCalls(t); got != "bootout label\nfiles\nbootstrap label.plist\n" {
		t.Errorf("called\n%s", got)
	}
}
