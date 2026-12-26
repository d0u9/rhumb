package deploy

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/d0u9/rhumb/bundle"
)

const jobLabel = "rhumb.node-1.job-01"

// scheduledBundle builds a container bundle for platform on a schedule, with
// more in its container section, and returns the instance's directory and the
// bundle's. The files of both are the same, so either may be the installed one.
func scheduledBundle(t *testing.T, root, platform, more, container string) (dir, dst string) {
	t.Helper()
	dir = filepath.Join(root, "job")
	src, dst := t.TempDir(), filepath.Join(t.TempDir(), "b")
	manifest := "schema: 1\nnode: node-1\ninstance: job-01\nservice: job\nruntime: docker\nplatform: " + platform + "\n" + more +
		"files:\n  - {path: app.conf, place: app.conf, mode: \"0600\"}\n  - {path: tools/run.sh, place: tools/run.sh, mode: \"0700\"}\n  - {path: own.yaml}\n" +
		"container:\n  dir: " + dir + "\n" + container
	for name, body := range map[string]string{bundle.ManifestFile: manifest, "app.conf": "x\n", "tools/run.sh": "echo \"ran in $PWD with $RUNTIME\" >ran\nexit 4\n", "own.yaml": "services: {}\n"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(src, name)), 0o700); err != nil {
			t.Fatal(err)
		}
		writeGoldenInput(t, filepath.Join(src, name), []byte(body), 0o600)
	}
	if err := Build(src, dst, Options{}); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("sh", "-n", filepath.Join(dst, "ctl")).CombinedOutput(); err != nil {
		t.Fatalf("ctl does not parse: %s", out)
	}
	return dir, dst
}

// Whoever the instance belongs to has to reach it: what an install creates above it
// is not private, and it is.
func TestContainer_DirectoriesAboveAreNotPrivate(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	above := filepath.Join(root, "srv")
	dir, dst := scheduledBundle(t, above, "darwin/arm64", "schedule: {every: 6h}\n", generated)
	writeGoldenInput(t, filepath.Join(testHome(t), "job"), []byte("\tstate = not running\n"), 0o600)
	if out, err := ctlRun(t, dst, fakeRuntime(t, root), "install", "--yes"); err != nil {
		t.Fatal(out)
	}
	// launchd gives ctl no longer than this, and the runtime the container its own.
	if plist := readString(t, filepath.Join(testHome(t), agentDir, jobLabel+".plist")); !strings.Contains(plist, "<key>ExitTimeOut</key><integer>60</integer>") {
		t.Errorf("plist\n%s", plist)
	}
	for path, want := range map[string]os.FileMode{above: 0o755, dir: 0o700} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v, %v", path, info.Mode(), err)
		}
	}
}

const generated = "  name: job-01\n  hostname: job-01\n  image: example:1\n  reload: [reread]\n  restart_on: [app.conf]\n"

// fakeRuntime is a runtime whose container runs while root/runs exists and ends
// with what root/code holds. It writes what it is asked into root/calls.
func fakeRuntime(t *testing.T, root string) (env []string) {
	t.Helper()
	bin := t.TempDir()
	writeGoldenInput(t, filepath.Join(bin, "docker"), []byte(`#!/bin/sh
cd '`+root+`'
case "$*" in
*State.Status*) if [ -e runs ]; then echo running 0 0/1; else echo exited "$(cat code 2>/dev/null || echo 0)" 0/1; fi; exit ;;
version*) [ ! -e down ]; exit ;;
*Config.User*) echo 1000 ;;
"container start"*) echo "$*" >>calls ;;
"container ls -q"*) [ ! -e once ] || echo once ;;
"container stop"*) echo "$*" >>calls; rm -f once runs ;;
"container wait"*) echo "$*" >>calls; while [ -e runs ]; do /bin/sleep 0.05; done ;;
esac
`), 0o755)
	compose := filepath.Join(bin, "compose")
	writeGoldenInput(t, compose, []byte(`#!/bin/sh
shift 4
cd '`+root+`'
case $1 in
ps) [ ! -e made ] || echo id; exit ;;
up) : >made ;;
stop) rm -f runs ;;
down) rm -f runs made ;;
esac
echo "$*" >>calls
`), 0o755)
	return []string{"COMPOSE=" + compose, "PATH=" + bin + ":" + os.Getenv("PATH")}
}

func takeCalls(t *testing.T, file string) string {
	t.Helper()
	data, _ := os.ReadFile(file)
	os.Remove(file)
	return strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(string(data)), "\n", "; "), jobLabel, "x")
}

func TestContainerSchedule_Launchd(t *testing.T) {
	for _, tc := range []struct{ name, more, container, create, stop, down string }{
		{"generated", "schedule: {every: 6h}\nstop_timeout: 20s\n", generated, "stop; up --no-start", "stop", "down"},
		{"own compose", "schedule: {every: 6h}\nstop_timeout: 20s\n", "  compose: own.yaml\n  run: tools/run.sh\n", "", "container stop once", "down"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			dir, dst := scheduledBundle(t, root, "darwin/arm64", tc.more, tc.container)
			env := fakeRuntime(t, root)
			home := testHome(t)
			writeGoldenInput(t, filepath.Join(home, "job"), []byte("\tstate = not running\n\tlast exit code = 0\n"), 0o600)
			agent := filepath.Join(home, agentDir, jobLabel+".plist")
			for _, step := range []struct{ verb, runtime, launchd, says string }{
				{"install", tc.create, "enable x; bootstrap x.plist", "schedule on, every 6h; starts at login\n"},
				{"install", tc.create, "bootout x; enable x; bootstrap x.plist", "schedule on, "},
				{"start", "", "", "schedule on, "},
				{"trigger", "", "kickstart x", ""},
				{"stop", tc.stop, "disable x; bootout x", ""},
				{"status", "", "", "schedule paused, every 6h; does not start at login until ./ctl start\n"},
				{"start", "", "enable x; bootstrap x.plist", "schedule on, "},
				{"uninstall", tc.down, "bootout x", "stopped; "},
			} {
				if step.verb == "stop" {
					writeGoldenInput(t, filepath.Join(root, "once"), nil, 0o600)
				}
				out, err := ctlRun(t, dst, env, step.verb, "--yes")
				runtime, launchd := takeCalls(t, filepath.Join(root, "calls")), takeCalls(t, filepath.Join(home, "calls"))
				if err != nil || runtime != step.runtime || launchd != step.launchd || !strings.Contains(out, step.says) {
					t.Errorf("%s: %v, runtime %q, launchd %q\n%s", step.verb, err, runtime, launchd, out)
				}
				if installed := step.verb != "uninstall"; exists(agent) != installed || exists(filepath.Join(dir, ".rhumb-scheduled")) != installed {
					t.Errorf("after %s: agent %t", step.verb, exists(agent))
				}
				if step.verb == "start" {
					plist := readString(t, agent)
					for _, want := range []string{"<string>" + dir + "/ctl</string>\n\t\t<string>launch</string>", "<key>Hour</key><integer>18</integer>",
						"<key>PATH</key><string>" + strings.TrimPrefix(strings.SplitN(env[1], ":", 2)[0], "PATH=") + ":/usr/local/bin:", "<key>COMPOSE</key><string>" + strings.TrimPrefix(env[0], "COMPOSE=") + "</string>",
						"<key>ExitTimeOut</key><integer>30</integer>", "<string>" + dir + "/.rhumb-schedule.log</string>"} {
						if !strings.Contains(plist, want) {
							t.Errorf("plist lacks %s:\n%s", want, plist)
						}
					}
				}
			}
		})
	}
}

// What the service manager runs ends when the program does, with its exit code,
// and a signal to it stops the container.
func TestContainerSchedule_Launch(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir, dst := scheduledBundle(t, root, "darwin/arm64", "schedule: {every: 6h}\n", generated)
	env := fakeRuntime(t, root)
	writeGoldenInput(t, filepath.Join(testHome(t), "job"), []byte("\tstate = not running\n\tlast exit code = 0\n"), 0o600)
	if out, err := ctlRun(t, dst, env, "install", "--yes"); err != nil {
		t.Fatal(out)
	}
	takeCalls(t, filepath.Join(root, "calls"))
	launch := func() *exec.Cmd {
		cmd := exec.Command("sh", filepath.Join(dir, "ctl"), "launch")
		cmd.Env = append(append(os.Environ(), "HOME="+testHome(t)), env...)
		return cmd
	}
	for _, code := range []int{0, 3} {
		writeGoldenInput(t, filepath.Join(root, "code"), fmt.Appendf(nil, "%d", code), 0o600)
		cmd := launch()
		out, _ := cmd.CombinedOutput()
		if calls := takeCalls(t, filepath.Join(root, "calls")); cmd.ProcessState.ExitCode() != code || !strings.HasPrefix(calls, "up --no-start; container start id") {
			t.Errorf("code %d: %v, %q\n%s", code, cmd.ProcessState, calls, out)
		}
	}

	writeGoldenInput(t, filepath.Join(root, "runs"), nil, 0o600)
	cmd := launch()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for range 200 {
		if data, _ := os.ReadFile(filepath.Join(root, "calls")); strings.Contains(string(data), "container wait") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cmd.Process.Signal(syscall.SIGTERM)
	cmd.Wait()
	if calls := takeCalls(t, filepath.Join(root, "calls")); cmd.ProcessState.ExitCode() != 143 || !strings.HasSuffix(calls, "; stop") {
		t.Errorf("after a signal: %v, %q", cmd.ProcessState, calls)
	}

	writeGoldenInput(t, filepath.Join(root, "down"), nil, 0o600)
	if out, err := launch().CombinedOutput(); err == nil || !strings.Contains(string(out), "runtime does not answer") || takeCalls(t, filepath.Join(root, "calls")) != "" {
		t.Errorf("without a runtime: %v %s", err, out)
	}
}

// Under systemd an install goes on during a run, and leaves the container to it.
// Under launchd it stops before it changes anything.
func TestContainerSchedule_InstallDuringARun(t *testing.T) {
	for _, tc := range []struct{ platform, running string }{{"linux/amd64", ""}, {"darwin/arm64", "an install would end that run"}} {
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		dir, dst := scheduledBundle(t, root, tc.platform, "schedule: {every: 6h}\n", generated)
		env := fakeRuntime(t, root)
		ctl := filepath.Join(dst, "ctl")
		// The job runs, whatever its manager, and registering it is another test's.
		text := strings.Replace(readString(t, ctl), "\ncheck_home\n", "\nrun_state() { echo running 1; }\ncheck_home\n", 1)
		if tc.running == "" {
			text = strings.Replace(text, "\ncheck_home\n", "\njob_preflight() { :; }\njob_plan() { :; }\njob_install() { :; }\npause_schedule() { :; }\nresume_schedule() { :; }\nschedule_on() { :; }\nrun_when() { echo; }\ncheck_home\n", 1)
		}
		writeGoldenInput(t, ctl, []byte(text), 0o755)
		out, err := ctlRun(t, dst, env, "install", "--yes")
		if calls := takeCalls(t, filepath.Join(root, "calls")); calls != "" || !strings.Contains(out, tc.running) || (err == nil) != (tc.running == "") || exists(dir) != (tc.running == "") {
			t.Errorf("%s: %v, %q\n%s", tc.platform, err, calls, out)
		}
	}
}

func TestContainerSchedule_LaunchOfAnOwnCompose(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir, dst := scheduledBundle(t, root, "darwin/arm64", "schedule: {every: 6h}\nstart: manual\n", "  compose: own.yaml\n  run: tools/run.sh\n")
	env := fakeRuntime(t, root)
	if out, err := ctlRun(t, dst, env, "install", "--yes"); err != nil || launchdCalls(t) != "" || !strings.Contains(out, "schedule paused, every 6h; starts only by ./ctl start") {
		t.Fatalf("%v\n%s", err, out)
	}
	cmd := exec.Command("sh", filepath.Join(dir, "ctl"), "launch")
	cmd.Env = append(append(os.Environ(), "HOME="+testHome(t)), env...)
	cmd.Run()
	if got := readString(t, filepath.Join(dir, "ran")); cmd.ProcessState.ExitCode() != 4 || got != "ran in "+dir+" with docker\n" {
		t.Errorf("%v, %q", cmd.ProcessState, got)
	}

	// A signal ends what the script started too.
	writeGoldenInput(t, filepath.Join(dir, "tools/run.sh"), []byte("echo $$ >pid\nwhile :; do /bin/sleep 0.05; done\n"), 0o700)
	writeGoldenInput(t, filepath.Join(root, "once"), nil, 0o600)
	cmd = exec.Command("sh", filepath.Join(dir, "ctl"), "launch")
	cmd.Env = append(append(os.Environ(), "HOME="+testHome(t)), env...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for range 200 {
		if exists(filepath.Join(dir, "pid")) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cmd.Process.Signal(syscall.SIGTERM)
	cmd.Wait()
	script := strings.TrimSpace(readString(t, filepath.Join(dir, "pid")))
	if calls := takeCalls(t, filepath.Join(root, "calls")); cmd.ProcessState.ExitCode() != 143 || calls != "container stop once" || alive(t, script) {
		t.Errorf("after a signal: %v, %q", cmd.ProcessState, calls)
	}
}

// A bundle that keeps the container running does not go over one on a schedule.
func TestContainerSchedule_IsUninstalledFirst(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	env := fakeRuntime(t, root)
	_, scheduled := scheduledBundle(t, root, "darwin/arm64", "schedule: {every: 6h}\n", generated)
	_, resident := scheduledBundle(t, root, "darwin/arm64", "", generated)
	writeGoldenInput(t, filepath.Join(testHome(t), "job"), []byte("\tstate = not running\n"), 0o600)
	if out, err := ctlRun(t, scheduled, env, "install", "--yes"); err != nil {
		t.Fatal(out)
	}
	takeCalls(t, filepath.Join(root, "calls"))
	out, err := ctlRun(t, resident, env, "install", "--yes")
	if calls := takeCalls(t, filepath.Join(root, "calls")); err == nil || calls != "" || !strings.Contains(out, "uninstall of the ctl that installed it") {
		t.Errorf("%v, %q\n%s", err, calls, out)
	}
}

// The systemd adapter, with the commands that need its machine replaced.
func TestContainerSchedule_Systemd(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir, dst := scheduledBundle(t, root, "linux/amd64", "schedule: {at: [\"03:00\"], catch_up: true}\nstop_timeout: 20s\n", generated)
	env := fakeRuntime(t, root)
	units := filepath.Join(root, "units")
	bin := t.TempDir()
	for name, body := range map[string]string{
		"id":    "case $1 in -un) echo alice ;; -gn) echo staff ;; *) cat '" + root + "/uid' ;; esac",
		"chown": ":",
		"stat":  "exec /bin/sh -c '" + real("stat") + " -c \"%u:%g:%a\" \"$0\" 2>/dev/null || " + real("stat") + " -f \"%u:%g:%Lp\" \"$0\"' \"$3\"",
		"systemctl": `cd '` + root + `'
for unit; do :; done
case "$1 $*" in
show*)
	[ -e "units/$unit" ] || { printf 'LoadState=not-found\nActiveState=inactive\n'; exit; }
	active=inactive; case $unit in *.timer) [ ! -e on ] || active=active ;; esac
	printf 'LoadState=loaded\nUnitFileState=%s\nActiveState=%s\n' "$([ -e on ] && echo enabled || echo disabled)" "$active"; exit ;;
is-*) [ -e on ]; exit ;;
stop*.timer) rm -f on ;;
*status*) exit ;;
enable*) : >on ;;
disable*) rm -f on ;;
esac
echo "$*" >>units.calls`,
	} {
		writeGoldenInput(t, filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755)
	}
	if err := os.Mkdir(units, 0o700); err != nil {
		t.Fatal(err)
	}
	ctl := filepath.Join(dst, "ctl")
	writeGoldenInput(t, ctl, []byte(strings.NewReplacer(unitRoot, units, systemdRun, units).Replace(readString(t, ctl))), 0o755)
	env[1] = strings.Replace(env[1], "PATH=", "PATH="+bin+":", 1)

	// Everything is asked of the runtime as the user who ran sudo.
	writeGoldenInput(t, filepath.Join(bin, "sudo"), []byte("#!/bin/sh\necho \"$1 $2 $3\" >>'"+root+"/sudo'\nwhile [ \"$1\" != env ]; do shift; done\nAS_USER=yes exec \"$@\"\n"), 0o755)
	for _, name := range []string{"compose", "docker"} {
		file := filepath.Join(filepath.Dir(strings.TrimPrefix(env[0], "COMPOSE=")), name)
		writeGoldenInput(t, file, []byte(strings.Replace(readString(t, file), "#!/bin/sh\n", "#!/bin/sh\n[ -n \"$AS_USER\" ] || { echo \"$0 as root\" >>'"+root+"/calls'; exit 1; }\n", 1)), 0o755)
	}
	env = append(env, "SUDO_USER=alice", "SUDO_UID="+strconv.Itoa(os.Getuid()), "SUDO_GID="+strconv.Itoa(os.Getgid()))
	writeGoldenInput(t, filepath.Join(root, "uid"), []byte("1001"), 0o600)
	if out, err := ctlRun(t, dst, env, "install", "--yes"); err == nil || !strings.Contains(out, "run this as root, through sudo or doas. Nothing was changed.") || exists(dir) {
		t.Fatalf("without root: %v\n%s", err, out)
	}
	writeGoldenInput(t, filepath.Join(root, "uid"), []byte("0"), 0o600)
	// A user the runtime refuses is told now, and not at the first run.
	writeGoldenInput(t, filepath.Join(root, "down"), nil, 0o600)
	if out, err := ctlRun(t, dst, env, "install", "--yes"); err == nil || !strings.Contains(out, "alice, as whom the schedule starts the container, cannot use docker") || exists(dir) {
		t.Fatalf("a user without the runtime: %v\n%s", err, out)
	}
	if err := os.Remove(filepath.Join(root, "down")); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct{ verb, runtime, systemd, says string }{
		{"install", "stop; up --no-start", "daemon-reload; enable x.timer; restart x.timer", "schedule on, at 03:00; starts at boot\n"},
		{"trigger", "", "start x.service", ""},
		{"install", "stop; up --no-start", "stop x.timer; daemon-reload; enable x.timer; restart x.timer", "schedule on, "},
		{"stop", "stop", "disable --now x.timer; stop x.service", ""},
		{"status", "", "", "schedule paused, at 03:00; does not start at boot until ./ctl start\n"},
		{"start", "", "enable x.timer; start x.timer", "schedule on, "},
	} {
		out, err := ctlRun(t, dst, env, step.verb, "--yes")
		runtime, systemd := takeCalls(t, filepath.Join(root, "calls")), takeCalls(t, filepath.Join(root, "units.calls"))
		if err != nil || runtime != step.runtime || systemd != step.systemd || !strings.Contains(out, step.says) {
			t.Errorf("%s: %v, runtime %q, systemd %q\n%s", step.verb, err, runtime, systemd, out)
		}
	}
	timer, service := readString(t, filepath.Join(units, jobLabel+".timer")), readString(t, filepath.Join(units, jobLabel+".service"))
	if !strings.Contains(timer, "OnCalendar=*-*-* 03:00:00\nPersistent=true\n") {
		t.Errorf("timer\n%s", timer)
	}
	for _, want := range []string{"Type=oneshot\nUser=alice\nGroup=staff\nWorkingDirectory=" + dir + "\nExecStart=\"/bin/sh\" \"" + dir + "/ctl\" \"launch\"\n", "TimeoutStopSec=30\n", "Environment=\"COMPOSE=", "Environment=\"PATH="} {
		if !strings.Contains(service, want) {
			t.Errorf("service lacks %s:\n%s", want, service)
		}
	}
	if sudo := readString(t, filepath.Join(root, "sudo")); !strings.HasPrefix(sudo, "-H -u alice\n") {
		t.Errorf("sudo %s", sudo)
	}
	out, err := ctlRun(t, dst, env, "uninstall", "--yes")
	if left, _ := filepath.Glob(filepath.Join(units, "*")); err != nil || len(left) > 0 || takeCalls(t, filepath.Join(root, "calls")) != "down" {
		t.Errorf("uninstall: %v, left %v\n%s", err, left, out)
	}
}

func TestContainerSchedule_Refusals(t *testing.T) {
	const head = "schema: 1\nnode: node-1\ninstance: job-01\nservice: job\nruntime: docker\n"
	const every = "schedule: {every: 6h}\n"
	const container = "container:\n  dir: /srv/docker/job\n" + generated
	for _, tc := range []struct{ name, manifest, want string }{
		{"no platform", head + every + container, "does not say its platform"},
		{"no manager", head + "platform: windows/amd64\n" + every + container, "no service manager"},
		{"catch up at login", head + "platform: darwin/arm64\nschedule: {every: 6h, catch_up: true}\n" + container, "catch_up is not supported by launchd"},
		{"at boot under launchd", head + "platform: darwin/arm64\nstart: boot\n" + every + container, "start: boot is not supported by launchd"},
		{"at login under systemd", head + "platform: linux/amd64\nstart: login\n" + every + container, "start: login is not supported by systemd"},
		{"restarted", head + "platform: linux/amd64\nrestart: always\n" + every + container, "runs again at its next time"},
		{"setup", head + "platform: linux/amd64\n" + every + container + "  setup: setup.sh\n", "setup and schedule exclude each other"},
		{"a mount of another owner under launchd", head + "platform: darwin/arm64\n" + every + container + "  mounts: [{source: /srv/docker/job/mnt/a, target: /a, create: true, owner: \"1001\"}]\n", "owner"},
	} {
		m, err := bundle.Parse([]byte(tc.manifest))
		if err != nil {
			t.Fatal(tc.name, err)
		}
		if err := Describe(m, Options{}).Err; err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}
	m, err := bundle.Parse([]byte(head + "platform: linux/amd64\n" + every + container))
	if err != nil {
		t.Fatal(err)
	}
	if compose, err := Compose(m); err != nil || !strings.Contains(string(compose), "restart: \"no\"\n") {
		t.Errorf("Docker starts it too: %v\n%s", err, compose)
	}
	if d := Describe(m, Options{}); d.Err != nil || !strings.Contains(strings.Join(d.Plan, "\n"), "Runs every 6h, from now and after every boot") {
		t.Errorf("%+v", d)
	}
}

// alive reports whether the process numbered pid is there.
func alive(t *testing.T, pid string) bool {
	t.Helper()
	n, err := strconv.Atoi(strings.TrimSpace(pid))
	if err != nil {
		t.Fatal(err)
	}
	return syscall.Kill(n, 0) == nil
}

// What a container keeps is all over mnt/, beside files ctl placed, so its directory moves
// whole; a process keeps everything in mnt/var/. An instance that is moved is told the right one.
func TestMovedInstance_NamesItsData(t *testing.T) {
	src := t.TempDir()
	manifest := strings.NewReplacer("  - {path: conf/a.conf, place: conf/a.conf, mode: \"0644\"}\n", "", "  - {path: conf/b.conf, place: conf/b.conf, mode: \"0644\"}\n", "",
		"  setup: setup.sh\n", "", "runtime: docker\n", "runtime: docker\nplatform: linux/amd64\nschedule: {every: 1h}\n").Replace(changesManifest("/srv/app", ""))
	writeGoldenInput(t, filepath.Join(src, "setup.sh"), nil, 0o600)
	writeGoldenInput(t, filepath.Join(src, bundle.ManifestFile), []byte(manifest), 0o600)
	dst := filepath.Join(t.TempDir(), "b")
	if err := Build(src, dst, Options{}); err != nil {
		t.Fatal(err)
	}
	if ctl := readString(t, filepath.Join(dst, "ctl")); !strings.Contains(ctl, "Move that whole directory to the new place") || strings.Contains(ctl, "mnt/var/ to the new one") {
		t.Error("a container is told the data of a process")
	}
}

// A container started from another directory says where its data is.
func TestMovedContainer_SaysWhereItsDataIs(t *testing.T) {
	for home, want := range map[string]string{"/srv/old/app": "It was started from host directory /srv/old/app, whose data stays there. To move the instance, run ./ctl uninstall there, without --purge, move that whole directory to host directory ", "": ""} {
		dir, bin := filepath.Join(t.TempDir(), "app"), t.TempDir()
		b := buildChangesBundle(t, dir, "", "")
		writeGoldenInput(t, filepath.Join(bin, "docker"), []byte("#!/bin/sh\ncase \"$*\" in *working_dir*) echo '"+home+"' ;; 'container ls -a'*) echo srv.app ;; *SecurityOptions*) echo name=seccomp ;; *Config.User*) echo 1000 ;; esac\n"), 0o755)
		out, err := ctlRun(t, b, []string{"COMPOSE=" + fakeCompose(t, filepath.Dir(dir)), "PATH=" + bin + ":" + os.Getenv("PATH")}, "install", "--yes")
		if err == nil || !strings.Contains(out, "starts empty") || !strings.Contains(out, want) || strings.Contains(out, "It was started from") != (want != "") || exists(dir) {
			t.Errorf("%q: %v\n%s", home, err, out)
		}
	}
}
