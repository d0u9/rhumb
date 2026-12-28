package deploy

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/runmode"
)

// Each manager keeps a run mode or refuses it; none keeps something near it.
func TestRunModeOfEachManager(t *testing.T) {
	hosts := map[string]string{"systemd": "linux/amd64", "launchd": "darwin/arm64"}
	for _, tc := range []struct {
		runs, start, restart string
		want                 string // of what is written, or the refusal
	}{
		{"docker", "", "", "restart: unless-stopped"},
		{"docker", "boot", "always", "restart: unless-stopped"},
		{"docker", "manual", "never", `restart: "no"`},
		{"docker", "manual", "on-failure", "restart: on-failure"},
		{"docker", "manual", "", "write restart: on-failure or never"},
		{"docker", "manual", "always", "write restart: on-failure or never"},
		{"docker", "", "never", "write restart: always or start: manual"},
		{"docker", "boot", "on-failure", "write restart: always or start: manual"},
		{"docker", "login", "", "write boot or manual"},
		{"systemd", "", "", "Restart=always\""},
		{"systemd", "boot", "on-failure", "Restart=on-failure\""},
		{"systemd", "manual", "never", "Restart=no\""},
		{"systemd", "login", "", "write boot or manual"},
		{"launchd", "", "", "<key>KeepAlive</key><true/>"},
		{"launchd", "login", "never", "<key>KeepAlive</key><false/>"},
		{"launchd", "manual", "on-failure", "<key>SuccessfulExit</key><false/>"},
		{"launchd", "boot", "", "write login or manual"},
		{"launchd", "", "sometimes", `restart: "sometimes" is not always`},
	} {
		name := fmt.Sprintf("%s start %q restart %q", tc.runs, tc.start, tc.restart)
		mode := "stop_timeout: 1m\n"
		if tc.start != "" {
			mode += "start: " + tc.start + "\n"
		}
		if tc.restart != "" {
			mode += "restart: " + tc.restart + "\n"
		}
		var src string
		opt, written, stop := Options{Platform: hosts[tc.runs], Binary: "/bin/sh"}, "ctl", map[string]string{
			"docker": "stop_grace_period: 60s", "systemd": "TimeoutStopSec=60\"", "launchd": "<key>ExitTimeOut</key><integer>60</integer>"}[tc.runs]
		if tc.runs == "docker" {
			src, opt, written = writeDockerExport(t), Options{}, "compose.yaml"
		} else {
			src = installedIn(t, defined(t, writeExport(t), testDefs), "/srv/rhumb")
		}
		manifest := filepath.Join(src, bundle.ManifestFile)
		writeGoldenInput(t, manifest, []byte(readString(t, manifest)+mode), 0o600)
		m, err := bundle.Read(src)
		if err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(t.TempDir(), "b")
		if err := Build(src, dst, opt); err != nil {
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%s: %v, want %q", name, err, tc.want)
			}
			if described := Describe(m, opt).Err; described == nil || !strings.Contains(err.Error(), described.Error()) {
				t.Errorf("%s: Build refuses it with %v and Describe with %v", name, err, described)
			}
			continue
		}
		if text := readString(t, filepath.Join(dst, written)); !strings.Contains(text, tc.want) || !strings.Contains(text, stop) {
			t.Errorf("%s: want %q and %q in\n%s", name, tc.want, stop, text)
		}
	}
}

// launchd cuts a longer time to stop short without a word.
func TestLaunchd_RefusesALongTimeToStop(t *testing.T) {
	src := installedIn(t, defined(t, writeExport(t), testDefs), "/srv/rhumb")
	manifest := filepath.Join(src, bundle.ManifestFile)
	writeGoldenInput(t, manifest, []byte(readString(t, manifest)+"stop_timeout: 61s\n"), 0o600)
	for platform, want := range map[string]string{"darwin/arm64": "write 60s or less", "linux/amd64": ""} {
		err := Build(src, filepath.Join(t.TempDir(), "b"), Options{Platform: platform, Binary: "/bin/sh"})
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v", platform, err)
		}
	}
}

func TestRestartOfAScheduleIsRefused(t *testing.T) {
	src := defined(t, goldenSrc(t, goldenCase{service: "example-schedule", platform: "linux/amd64"}), goldenDefs(t))
	manifest := filepath.Join(src, bundle.ManifestFile)
	writeGoldenInput(t, manifest, []byte(readString(t, manifest)+"restart: always\n"), 0o600)
	if err := Build(src, filepath.Join(t.TempDir(), "b"), Options{Platform: "linux/amd64"}); err == nil || !strings.Contains(err.Error(), runmode.ErrSchedule.Error()) {
		t.Errorf("got %v", err)
	}
}

// systemdModeHarness is systemdHarness of service in mode.
func systemdModeHarness(t *testing.T, service, mode string) (string, func(string, ...string) (string, error)) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := goldenCase{service: service, platform: "linux/amd64"}
	src, dst := defined(t, goldenSrc(t, c), goldenDefs(t)), filepath.Join(t.TempDir(), "b")
	manifest := filepath.Join(src, bundle.ManifestFile)
	writeGoldenInput(t, manifest, []byte(readString(t, manifest)+mode), 0o600)
	if err := Build(src, dst, goldenOptions(c)); err != nil {
		t.Fatal(err)
	}
	return root, systemdHarnessOf(t, root, readString(t, filepath.Join(dst, "ctl")))
}

func systemctlCalls(calls, label string) string {
	var out []string
	for line := range strings.Lines(calls) {
		if rest, ok := strings.CutPrefix(line, "systemctl "); ok && !strings.HasPrefix(rest, "--no-pager") {
			out = append(out, strings.ReplaceAll(strings.TrimSpace(rest), label, "x"))
		}
	}
	return strings.Join(out, "; ")
}

func TestSystemd_RunCommands(t *testing.T) {
	for _, tc := range []struct {
		mode  string
		steps [][2]string
	}{
		{"", [][2]string{
			{"install", "daemon-reload; enable x.service; restart x.service"},
			{"stop", "disable --now x.service"},
			{"start", "enable x.service; start x.service"},
			{"restart", "enable x.service; restart x.service"},
		}},
		{"start: manual\nrestart: never\n", [][2]string{
			{"install", "daemon-reload"},
			{"start", "start x.service"},
			// It ran, so it runs with the new files.
			{"install", "daemon-reload; restart x.service"},
			{"stop", "stop x.service"},
			{"install", "daemon-reload"},
		}},
	} {
		_, run := systemdModeHarness(t, "example-path", tc.mode)
		for _, step := range tc.steps {
			calls, err := run(step[0])
			if got := systemctlCalls(calls, "rhumb.node-1.example-path-01"); err != nil || got != step[1] {
				t.Errorf("%q %s: %v, called %q, want %q", tc.mode, step[0], err, got, step[1])
			}
		}
	}
	// One that boot started is taken off it when the new bundle says manual.
	root, run := systemdModeHarness(t, "example-path", "start: manual\nrestart: never\n")
	if err := os.Mkdir(filepath.Join(root, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	unit := "rhumb.node-1.example-path-01.service"
	for _, name := range []string{unit, "state/" + unit + ".enabled"} {
		writeGoldenInput(t, filepath.Join(root, name), nil, 0o600)
	}
	calls, err := run("install")
	if got := systemctlCalls(calls, "rhumb.node-1.example-path-01"); err != nil || got != "daemon-reload; disable x.service" {
		t.Errorf("from boot to manual: %v, %q", err, got)
	}
}

func TestSystemd_ManualScheduleStartsNothing(t *testing.T) {
	_, run := systemdModeHarness(t, "example-schedule", "start: manual\n")
	for _, step := range [][2]string{
		{"install", "daemon-reload"}, {"start", "start x.timer"}, {"stop", "stop x.timer; stop x.service"},
	} {
		calls, err := run(step[0])
		if got := systemctlCalls(calls, "rhumb.node-1.example-schedule-01"); err != nil || got != step[1] {
			t.Errorf("%s: %v, called %q, want %q", step[0], err, got, step[1])
		}
	}
}

func TestSystemd_ReportsAProgramThatDoesNotStayUp(t *testing.T) {
	root, run := systemdModeHarness(t, "example-path", "")
	writeGoldenInput(t, filepath.Join(root, "dies"), nil, 0o600)
	calls, err := run("start")
	if err == nil {
		t.Fatal("started without being installed")
	}
	if calls, err = run("install"); err == nil || !strings.Contains(calls, "journalctl --no-pager -u rhumb.node-1.example-path-01 -n 20") {
		t.Errorf("%v\n%s", err, calls)
	}
	if !exists(filepath.Join(root, "rhumb.node-1.example-path-01.service")) {
		t.Error("the unit is gone")
	}
	// 1 is an exit with that status, and 2 the signal of that number.
	for how, want := range map[string]string{"1": "stopped, last exit code 3; ", "2": "stopped, last exit code 131; "} {
		writeGoldenInput(t, filepath.Join(root, "dies"), []byte(how), 0o600)
		cmd := exec.Command("sh", filepath.Join(root, "ctl"), "status")
		cmd.Env = append(os.Environ(), "PATH="+scheduleTestPath(t))
		if out, _ := cmd.Output(); !strings.HasPrefix(string(out), want) {
			t.Errorf("how %s: %s, want %s", how, out, want)
		}
	}
	calls, err = run("uninstall")
	if got := systemctlCalls(calls, "rhumb.node-1.example-path-01"); err != nil || got != "disable --now x; daemon-reload; reset-failed x.service" {
		t.Errorf("uninstall: %v, %q", err, got)
	}
}

// containerRun is a container bundle with mode, and its commands on a fake
// runtime whose container is there once it was brought up.
func containerRun(t *testing.T, mode, state string) (dir string, run func(args ...string) (string, string, error)) {
	t.Helper()
	root := t.TempDir()
	dir = filepath.Join(root, "app")
	b := buildChangesBundle(t, dir, "", mode)
	bin := t.TempDir()
	writeGoldenInput(t, filepath.Join(bin, "docker"), []byte("#!/bin/sh\ncase \"$*\" in\n*State.Status*) echo "+state+" ;;\n*Config.User*) echo 1000 ;;\nnetwork*) echo 172.29.0.0/24 ;;\nesac\n"), 0o755)
	compose := filepath.Join(bin, "compose")
	writeGoldenInput(t, compose, []byte("#!/bin/sh\nshift 4\n[ \"$1\" = ps ] || echo \"$*\" >>'"+root+"/calls'\ncase $1 in\nps) [ ! -f '"+root+"/up' ] || echo id ;;\nup) : >'"+root+"/up' ;;\nstop | down) rm -f '"+root+"/up' ;;\nesac\n"), 0o755)
	return dir, func(args ...string) (string, string, error) {
		t.Helper()
		os.Remove(filepath.Join(root, "calls"))
		out, err := ctlRun(t, b, []string{"COMPOSE=" + compose, "PATH=" + bin + ":" + os.Getenv("PATH")}, args...)
		calls, _ := os.ReadFile(filepath.Join(root, "calls"))
		return out, strings.ReplaceAll(strings.TrimSpace(string(calls)), "\n", "; "), err
	}
}

func TestContainer_RunCommands(t *testing.T) {
	for _, tc := range []struct {
		mode  string
		steps [][3]string // command, what compose is asked, what is printed or "setup" when it runs
	}{
		{"", [][3]string{
			{"install", "up -d", "setup"},
			{"status", "", "running; starts with the container runtime\n"},
			{"stop", "stop", ""},
			{"status", "", "stopped; does not start with the container runtime until ./ctl start\n"},
			{"start", "up -d", ""},
			{"restart", "stop; up -d", ""},
			{"logs", "logs --tail 100", ""},
			{"logs -f -n 5", "logs --tail 5 -f", ""},
			{"uninstall", "down", ""},
		}},
		{"start: manual\nrestart: never\n", [][3]string{
			{"install", "", "./ctl start runs it"},
			// What install left to do is done with the first container.
			{"start", "up -d", "setup"},
			{"status", "", "running; starts only by ./ctl start\n"},
			{"install", "up -d", "setup"},
			{"stop", "stop", ""},
			{"install", "", "./ctl start runs it"},
		}},
	} {
		dir, run := containerRun(t, tc.mode, "running 0 0/1")
		seen := filepath.Join(dir, "seen.txt")
		for _, step := range tc.steps {
			args := strings.Fields(step[0])
			if args[0] != "logs" {
				args = append(args, "--yes")
			}
			os.Remove(seen)
			out, calls, err := run(args...)
			if exists(seen) != (step[2] == "setup") {
				t.Errorf("%q %s: setup ran %t", tc.mode, step[0], exists(seen))
			}
			step[2] = strings.TrimPrefix(step[2], "setup")
			if err != nil || calls != step[1] || !strings.Contains(out, step[2]) {
				t.Errorf("%q %s: %v, called %q, want %q; printed\n%s", tc.mode, step[0], err, calls, step[1], out)
			}
		}
	}
	_, run := containerRun(t, "", "running 0 0/1")
	if out, calls, err := run("stop"); err == nil || calls != "" || !strings.Contains(out, "not installed") {
		t.Errorf("stop before install: %v, %q\n%s", err, calls, out)
	}
}

func TestContainer_ReportsAProgramThatDoesNotStayUp(t *testing.T) {
	for _, tc := range []struct {
		mode, state string
		ok          bool
	}{
		{"", "restarting 1 3/2", false},
		{"", "exited 0 0/1", false},
		{"start: manual\nrestart: never\n", "exited 1 0/1", false},
		{"start: manual\nrestart: never\n", "exited 0 0/1", true},
	} {
		dir, run := containerRun(t, tc.mode, tc.state)
		run("install", "--yes")
		out, calls, err := run("start", "--yes")
		if (err == nil) != tc.ok || strings.Contains(out, "does not stay up") == tc.ok || strings.Contains(calls, "logs --tail 20") == tc.ok {
			t.Errorf("%q %s: %v, called %q\n%s", tc.mode, tc.state, err, calls, out)
		}
		if !exists(filepath.Join(dir, "compose.yaml")) {
			t.Error("not installed")
		}
	}
}

// A command that has another name now says so, on every manager, and does
// nothing.
func TestReplacedCommands(t *testing.T) {
	_, launchd := launchdBundle(t, "")
	_, container := containerRun(t, "", "running 0 0/1")
	for verb, want := range map[string]string{
		"up": "./ctl start", "down": "./ctl stop", "reload": "./ctl restart",
		"enable": "start in the service's deploy.yaml", "disable": "./ctl stop",
	} {
		if out := launchd(false, verb); !strings.Contains(out, "ctl "+verb+" is no longer a command") || !strings.Contains(out, want) {
			t.Errorf("%s: %s", verb, out)
		}
		if out, calls, err := container(verb); err == nil || calls != "" || !strings.Contains(out, want) {
			t.Errorf("%s: %v %q\n%s", verb, err, calls, out)
		}
	}
	if out, calls, err := container("logs", "--help"); err != nil || calls != "" || !strings.Contains(out, "./ctl install") {
		t.Errorf("logs --help: %v %q\n%s", err, calls, out)
	}
	for _, args := range [][]string{{"-n"}, {"-n", "x"}, {"--since", "1h"}} {
		if out, calls, err := container(append([]string{"logs"}, args...)...); err == nil || calls != "" || !strings.Contains(out, "usage: ./ctl logs") {
			t.Errorf("logs %v: %v %q\n%s", args, err, calls, out)
		}
	}
}

// The program gets the system's PATH, whoever installs it, and the directories
// of what it requires.
func TestServicePathIsNotTheInstallers(t *testing.T) {
	src, defs, dst := writeExport(t), t.TempDir(), t.TempDir()
	writeGoldenInput(t, filepath.Join(defs, "example-client.yaml"), []byte("binary: {name: sh, path: /bin/sh}\ncommand: [/bin/sh, -c, 'echo $PATH']\nrequires: [ls, example-helper, true]\n"), 0o600)
	if err := Build(defined(t, src, defs), dst, Options{Platform: "darwin/arm64"}); err != nil {
		t.Fatal(err)
	}
	tools, other := t.TempDir(), t.TempDir()
	path := "PATH=" + other + ":" + tools + ":" + os.Getenv("PATH")
	if out, err := ctlRun(t, dst, []string{path}, "install", "--yes"); err == nil || !strings.Contains(out, "this bundle needs programs that are not on $PATH: example-helper;") {
		t.Fatalf("%v\n%s", err, out)
	}
	writeGoldenInput(t, filepath.Join(tools, "example-helper"), []byte("#!/bin/sh\n"), 0o755)
	if out, err := ctlRun(t, dst, []string{path}, "install", "--yes"); err != nil || !strings.Contains(out, "example-helper is in "+tools) {
		t.Fatalf("%v\n%s", err, out)
	}
	// A stand-in of a version manager finds its program by the home of a person.
	shims := filepath.Join(t.TempDir(), "shims")
	if err := os.Mkdir(shims, 0o700); err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, filepath.Join(shims, "example-helper"), []byte("#!/bin/sh\n"), 0o755)
	launchdCalls(t)
	if out, err := ctlRun(t, dst, []string{"PATH=" + shims + ":" + strings.TrimPrefix(path, "PATH=")}, "install", "--yes"); err == nil || !strings.Contains(out, "picks a version by your own settings") || launchdCalls(t) != "" {
		t.Errorf("a stand-in: %v\n%s", err, out)
	}
	// A run in the foreground has the PATH of the service, not of who runs it.
	if out, err := ctlRun(t, dst, []string{"PATH=" + shims + ":" + os.Getenv("PATH")}, "run"); err != nil || !strings.Contains(out, "/mnt/bin:"+tools+":"+launchdManager{}.systemPath()+"\n") {
		t.Errorf("run: %v\n%s", err, out)
	}
	plist := readString(t, filepath.Join(testHome(t), agentDir, clientLabel+".plist"))
	if !strings.Contains(plist, "/mnt/bin:"+tools+":"+launchdManager{}.systemPath()+"</string>") {
		t.Errorf("PATH in\n%s", plist)
	}
}

// registered_path reads back what the unit was written with.
func TestSystemd_RunHasThePathOfTheUnit(t *testing.T) {
	root := t.TempDir()
	ctl := goldenBuild(t, goldenDefs(t), goldenCase{service: "example-path", platform: "linux/amd64"})
	unit := filepath.Join(root, "x.service")
	script := "set -eu\nUNIT=" + shQuote(unit) + "\n" + shellFunction(t, ctl, "unit_word") + "\n" + shellFunction(t, ctl, "registered_path") + "\n"
	const path = `/srv/a%b/mnt/bin:/opt/c"d\e:/usr/bin`
	out, err := runShell(t, script+"registered_path\nprintf 'Environment=%s\\n' \"$(unit_word \"PATH=$P\")\" >\"$UNIT\"\nregistered_path", []string{"P=" + path})
	if err != nil || out != path+"\n" {
		t.Errorf("%v, got %q", err, out)
	}
}

func TestDescribe_SaysWhenItStarts(t *testing.T) {
	src := writeDockerExport(t)
	manifest := filepath.Join(src, bundle.ManifestFile)
	plain := readString(t, manifest)
	for mode, want := range map[string]string{"": "Starts now and with the container runtime", "start: manual\nrestart: never\n": "Starts only by ctl start"} {
		writeGoldenInput(t, manifest, []byte(plain+mode), 0o600)
		m, err := bundle.Read(src)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(Describe(m, Options{}).Plan, "; "); got != want {
			t.Errorf("%q: %q, want %q", mode, got, want)
		}
	}
}

// Nothing tells anyone to run a command that has another name now.
func TestNoTextNamesAReplacedCommand(t *testing.T) {
	replaced := regexp.MustCompile("(?:^|[^a-z])ctl`? (up|down|reload|enable|disable)\\b|`(up|down)`")
	seen := 0
	for _, dir := range []string{"../docs", "../migrate", "../cli", "../engine", "../examples", "../README.md", "."} {
		err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || path == "run_ctl.go" || strings.HasSuffix(path, "_test.go") {
				return err
			}
			seen++
			for line := range strings.Lines(readString(t, path)) {
				// What ctl itself answers such a command with.
				if !strings.HasPrefix(line, "replaced() ") && !strings.Contains(line, ") replaced ") && replaced.MatchString(line) {
					t.Errorf("%s: %s", path, strings.TrimSpace(line))
				}
			}
			return nil
		})
		if err != nil {
			t.Error(err)
		}
	}
	if seen < 100 {
		t.Errorf("read only %d files", seen)
	}
}
