package deploy

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
)

// The tests install launchd bundles for darwin/arm64 on any machine. Elsewhere
// a launchctl that knows no service, and a sysctl that tells of such a Mac,
// stand in for its own.
func TestMain(m *testing.M) {
	if runtime.GOOS == "darwin" && runtime.GOARCH == "arm64" {
		os.Exit(m.Run())
	}
	dir, err := os.MkdirTemp("", "rhumb-mac-")
	if err != nil {
		panic(err)
	}
	for name, body := range map[string]string{"launchctl": "exit 1", "sysctl": "echo 1"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			panic(err)
		}
	}
	if err := os.Setenv("PATH", dir+":"+os.Getenv("PATH")); err != nil {
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// A machine another service manager runs is left as it was.
func TestHostCtlRefusesAMachineItsManagerDoesNotRun(t *testing.T) {
	defs := goldenDefs(t)
	for _, tc := range []struct{ platform, manager, present string }{
		{"linux/arm64", "systemd", systemdManager{}.present()},
		{"darwin/amd64", "launchd", launchdManager{}.present()},
	} {
		dir := filepath.Join(t.TempDir(), "installed")
		ctl := goldenBuild(t, defs, goldenCase{service: "example-client", platform: tc.platform, dir: dir})
		if !strings.Contains(ctl, tc.present+" && return 0") {
			t.Fatalf("%s: ctl does not look for its manager", tc.platform)
		}
		b := t.TempDir()
		writeGoldenInput(t, filepath.Join(b, "ctl"), []byte(strings.Replace(ctl, tc.present, "false", 1)), 0o755)
		for _, verb := range []string{"install", "uninstall", "start", "stop", "reload", "status", "logs", "link", "unlink"} {
			out, err := ctlRun(t, b, []string{"HOME=" + b}, verb, "--yes")
			if err == nil || !strings.Contains(out, "registers with "+tc.manager+", which does not run this machine. Nothing was changed.") {
				t.Errorf("%s %s: %v\n%s", tc.platform, verb, err, out)
			}
		}
		if entries, err := os.ReadDir(b); err != nil || len(entries) != 1 || exists(dir) {
			t.Errorf("%s: changed the machine: %v, %v", tc.platform, entries, err)
		}
	}
}

func TestServiceManagerOfTheNode(t *testing.T) {
	defs := goldenDefs(t)
	for _, tc := range []struct{ platform, manager, want string }{
		{"linux/amd64", "systemd", ""},
		{"darwin/arm64", "launchd", ""},
		{"linux/amd64", "launchd", "service_manager launchd does not run on platform linux/amd64"},
		{"linux/amd64", "example-init", `service_manager "example-init" is not one of launchd, systemd`},
		{"linux/x86_64", "", `"x86_64" is no architecture`},
	} {
		src := defined(t, goldenSrc(t, goldenCase{service: "example-client", platform: tc.platform}), defs)
		m, err := bundle.Read(src)
		if err != nil {
			t.Fatal(err)
		}
		m.Platform, m.ServiceManager = tc.platform, tc.manager
		data, err := bundle.Encode(m)
		if err != nil {
			t.Fatal(err)
		}
		writeGoldenInput(t, filepath.Join(src, bundle.ManifestFile), data, 0o600)
		opt := Options{Download: DownloadInstall}
		described := Describe(m, opt)
		built := Build(src, filepath.Join(t.TempDir(), "b"), opt)
		if tc.want == "" {
			if described.Err != nil || built != nil || described.Manager != tc.manager {
				t.Errorf("%s %s: %+v, %v", tc.platform, tc.manager, described, built)
			}
			continue
		}
		for _, err := range []error{described.Err, built} {
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%s %s: got %v, want %q", tc.platform, tc.manager, err, tc.want)
			}
		}
	}
}

// runtimeShell is the runtime block of a container ctl, with docker and
// compose answering as given.
func runtimeShell(t *testing.T, docker string) (string, []string) {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "b")
	if err := Build(writeDockerExport(t), dst, Options{}); err != nil {
		t.Fatal(err)
	}
	_, block, ok := strings.Cut(readString(t, filepath.Join(dst, "ctl")), "\nRUNTIME=docker\n")
	block, _, end := strings.Cut(block, "\nimage_exists()")
	if !ok || !end {
		t.Fatal("no runtime block")
	}
	bin := t.TempDir()
	writeGoldenInput(t, filepath.Join(bin, "docker"), []byte("#!/bin/sh\n"+docker), 0o755)
	return "set -eu\nRUNTIME=docker\n" + block + "\n", []string{"PATH=" + bin + ":" + os.Getenv("PATH"), "COMPOSE=docker compose"}
}

func runShell(t *testing.T, script string, env []string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	writeGoldenInput(t, filepath.Join(dir, "ctl"), []byte(script), 0o755)
	return ctlRun(t, dir, env)
}

func TestContainerOnANetworkNeedsRecentDocker(t *testing.T) {
	script, env := runtimeShell(t, `case "$1" in version) echo "$DOCKER_HAS" ;; compose) echo "$COMPOSE_HAS" ;; esac`)
	for _, tc := range []struct{ docker, compose, want string }{
		{"28.0.0", "2.33.1", ""},
		{"29.10.2", "v5.8.1", ""},
		{"28.0.1+dfsg1", "2.40.0-desktop.1", ""},
		{"27.5.1", "2.33.1", "needs Docker 28.0.0 or later, and this machine has 27.5.1"},
		{"28.0.0", "2.33.0", "needs Docker Compose 2.33.1 or later, and this machine has 2.33.0"},
		{"28.0.0", "2.9.9", "needs Docker Compose 2.33.1"},
		{"", "2.33.1", "this machine has none that answers"},
	} {
		out, err := runShell(t, script+"runtime_preflight", append(env, "DOCKER_HAS="+tc.docker, "COMPOSE_HAS="+tc.compose))
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(out, tc.want)) {
			t.Errorf("%s with %s: %v, %q", tc.docker, tc.compose, err, out)
		}
	}
}

// A subnet is compared whole, not found inside another.
func TestNetworkFitsItsSubnet(t *testing.T) {
	script, env := runtimeShell(t, `printf '%s\n' 2001:db8::/64 172.29.0.0/24`)
	for subnet, want := range map[string]string{"172.29.0.0/24": "fits\n", "2001:db8::/64": "fits\n", "72.29.0.0/24": "no\n", "172.29.0.0/2": "no\n", "172.29.0.0/16": "no\n"} {
		if out, err := runShell(t, script+"if network_fits apps "+shQuote(subnet)+"; then echo fits; else echo no; fi", env); err != nil || out != want {
			t.Errorf("%s: %v, %q", subnet, err, out)
		}
	}
}

// A program is installed only where it runs, and where ctl cannot tell, it
// says so.
func TestHostInstallChecksTheArchitecture(t *testing.T) {
	defs := goldenDefs(t)
	// mac is what sysctl and arch answer: Apple silicon, and with Rosetta.
	type mac struct{ silicon, rosetta string }
	for _, tc := range []struct {
		platform, uname string
		mac             mac
		want            string // "" runs, "?" may run, else the machine refused
	}{
		{"linux/amd64", "x86_64", mac{}, ""},
		{"linux/amd64", "aarch64", mac{}, "aarch64"},
		{"linux/386", "i686", mac{}, ""},
		{"linux/386", "x86_64", mac{}, "?"},
		{"linux/arm64", "aarch64", mac{}, ""},
		{"linux/arm64", "x86_64", mac{}, "x86_64"},
		{"linux/arm", "armv7l", mac{}, ""},
		{"linux/arm", "aarch64", mac{}, "?"},
		{"linux/loong64", "loongarch64", mac{}, ""},
		{"linux/mipsle", "mips", mac{}, "?"},
		{"linux/mips64le", "mips64", mac{}, "?"},
		{"linux/mips64le", "x86_64", mac{}, "x86_64"},
		{"linux/riscv64", "riscv64", mac{}, ""},
		{"linux/ppc64le", "ppc64le", mac{}, ""},
		{"darwin/arm64", "arm64", mac{"1", "0"}, ""},
		{"darwin/arm64", "x86_64", mac{"1", "0"}, ""}, // a translated shell
		{"darwin/arm64", "x86_64", mac{"0", "1"}, "x86_64"},
		{"darwin/amd64", "x86_64", mac{"0", "1"}, ""},
		{"darwin/amd64", "arm64", mac{"1", "0"}, ""},
		{"darwin/amd64", "arm64", mac{"1", "1"}, "arm64 without Rosetta"},
	} {
		ctl := goldenBuild(t, defs, goldenCase{service: "example-path", platform: tc.platform})
		if !strings.Contains(ctl, "\n[ \"${1:-}\" != install ] || check_architecture\n") {
			t.Fatalf("%s: install does not ask for the architecture", tc.platform)
		}
		fakes := "uname() { echo " + tc.uname + "; }\nsysctl() { echo " + tc.mac.silicon + "; }\narch() { return " + cmp.Or(tc.mac.rosetta, "1") + "; }\n"
		out, err := runShell(t, "set -eu\n"+fakes+shellFunction(t, ctl, "check_architecture")+"\ncheck_architecture", nil)
		var ok bool
		switch tc.want {
		case "":
			ok = err == nil && out == ""
		case "?":
			ok = err == nil && strings.Contains(out, "this bundle is for "+tc.platform+". This machine is "+tc.uname+", and ctl cannot tell")
		default:
			ok = err != nil && strings.Contains(out, "this bundle is for "+tc.platform+", and this machine is "+tc.want+". Nothing was changed.")
		}
		if !ok {
			t.Errorf("%s on %s %v: %v, %q", tc.platform, tc.uname, tc.mac, err, out)
		}
	}
}

// Every step of a container's ctl that starts it asks for the versions, and
// for the device its network needs, before it changes anything.
func TestContainerCtlChecksTheMachineFirst(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "app")
	b := buildChangesBundle(t, dir, "", `memberships:
  - {network: home, subnet: 10.0.0.0/24, gateway: 10.0.0.254, parent: example0, ip: 10.0.0.21, mac: "02:00:00:00:00:21"}
`)
	bin := t.TempDir()
	calls := filepath.Join(bin, "calls")
	writeGoldenInput(t, filepath.Join(bin, "docker"), []byte(`#!/bin/sh
case "$1 $2" in
version*) echo "$DOCKER_HAS" ;;
"compose version") echo 2.40.0 ;;
"network inspect") exit 1 ;;
"image inspect" | "container ls" | "compose --project-directory") ;;
*) echo "$*" >>'`+calls+`' ;;
esac
`), 0o755)
	env := []string{"PATH=" + bin + ":" + os.Getenv("PATH")}
	for _, verb := range []string{"install", "up"} {
		out, err := ctlRun(t, b, append(env, "DOCKER_HAS=27.5.1"), verb, "--yes")
		if err == nil || !strings.Contains(out, "needs Docker 28.0.0 or later") || exists(dir) || exists(calls) {
			t.Errorf("%s with an old Docker: %v\n%s", verb, err, out)
		}
	}
	out, err := ctlRun(t, b, append(env, "DOCKER_HAS=28.0.0"), "install", "--yes")
	if err == nil || !strings.Contains(out, "no network device example0") || exists(calls) {
		t.Errorf("without the device: %v\n%s", err, out)
	}
}

func TestLeftovers_SystemdUnitsAreRemovedByHand(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	units := filepath.Join(root, unitRoot)
	if err := os.MkdirAll(units, 0o755); err != nil {
		t.Fatal(err)
	}
	// The unit as ctl writes it, with the bundle it names.
	ctl := goldenBuild(t, goldenDefs(t), goldenCase{service: "example-path", platform: "linux/amd64"})
	header, _, _ := strings.Cut(strings.SplitN(ctl, "render_unit() {\n\t{\n", 2)[1], "echo \"[Unit]\"")
	writeUnit := func(name, dir, tool string) string {
		text, err := runShell(t, "DIR="+shQuote(dir)+"\nMARK=\"# "+tool+"-bundle: $DIR\"\n"+header, nil)
		if err != nil {
			t.Fatal(err)
		}
		unit := filepath.Join(units, name)
		writeGoldenInput(t, unit, []byte(text+"[Unit]\n"), 0o644)
		return unit
	}
	here := t.TempDir()
	writeGoldenInput(t, filepath.Join(here, "ctl"), nil, 0o755)
	gone := filepath.Join(t.TempDir(), "example app")
	writeUnit("rhumb.node-1.here.service", here, "rhumb")
	writeUnit("rhumb.node-1.unmounted.service", filepath.Join(gone, "deeper", "app"), "rhumb")
	writeUnit("rhumb.node-1.acme.service", gone, "acme")
	writeUnit("example.node-1.other.service", gone, "rhumb")
	writeGoldenInput(t, filepath.Join(units, "rhumb.foreign.service"), []byte("[Unit]\n"), 0o644)
	timer, service := writeUnit("rhumb.node-1.app.timer", gone, "rhumb"), writeUnit("rhumb.node-1.app.service", gone, "rhumb")

	got, err := Scan{Root: root, Home: home}.Leftovers()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Path != timer || got[1].Path != service || got[0].Bundle != gone || got[0].Label != "rhumb.node-1.app" {
		t.Fatalf("got %+v", got)
	}
	if err := got[1].Remove(); err == nil || !exists(service) {
		t.Errorf("gc removed a unit of root's: %v", err)
	}
	if searched := strings.Join(Scan{Root: root, Home: home}.Searched(), " "); !strings.Contains(searched, units) || !strings.Contains(searched, home) {
		t.Errorf("searched %s", searched)
	}
}

// The script gc prints does what uninstall would have: it keeps a unit that
// was edited, and brings back the one the bundle had replaced as it ran.
func TestRemoveUnit(t *testing.T) {
	const fakes = `systemctl() { case $1 in is-enabled) echo "$ENABLED" ;; *) echo "systemctl $*" ;; esac; }
stat() { echo 0:0:644; }
sha256sum() { shasum -a 256; }
`
	digest := func(text string) string { return fmt.Sprintf("0:0:644 %x  -\n", sha256.Sum256([]byte(text))) }
	for _, tc := range []struct {
		name, unit, original, before, enabled, owner, want string
	}{
		{"created", "ours", "", "absent inactive", "enabled", "", "systemctl disable --now x.service\nsystemctl daemon-reload\n"},
		{"of a timer", "ours", "", "absent inactive", "static", "", "systemctl stop x.service\nsystemctl daemon-reload\n"},
		{"replaced", "ours", "theirs", "enabled active", "enabled", "", "systemctl disable --now x.service\nsystemctl daemon-reload\nsystemctl enable x.service\nsystemctl start x.service\n"},
		{"replaced, stopped", "ours", "theirs", "disabled inactive", "enabled", "", "systemctl disable --now x.service\nsystemctl daemon-reload\n"},
		{"edited", "edited", "theirs", "enabled active", "enabled", "", ""},
		{"of another bundle", "ours", "", "absent inactive", "enabled", "x:/other", ""},
	} {
		unit := filepath.Join(t.TempDir(), "x.service")
		l := Leftover{Path: unit, Label: "x", Bundle: "/srv/gone"}
		record := recordPath(unit)
		if err := os.Mkdir(record, 0o700); err != nil {
			t.Fatal(err)
		}
		files := map[string]string{unit: tc.unit, "owner": cmp.Or(tc.owner, "x:/srv/gone") + "\n", "installed": digest("ours"), "baseline": "absent\n", "systemd": tc.before + "\n"}
		if tc.original != "" {
			files["original"], files["baseline"] = tc.original, digest(tc.original)
		}
		for name, body := range files {
			if !filepath.IsAbs(name) {
				name = filepath.Join(record, name)
			}
			writeGoldenInput(t, name, []byte(body), 0o600)
		}
		out, err := runShell(t, fakes+removeUnit(l), []string{"ENABLED=" + tc.enabled})
		if tc.want == "" {
			if err == nil || !strings.Contains(out, "resolve it by hand") || strings.Contains(out, "systemctl") || readString(t, unit) != tc.unit || !exists(record) {
				t.Errorf("%s: %v\n%s", tc.name, err, out)
			}
			continue
		}
		if err != nil || out != tc.want || exists(record) || exists(unit) != (tc.original != "") {
			t.Errorf("%s: %v\n%s", tc.name, err, out)
		}
		if tc.original != "" && readString(t, unit) != tc.original {
			t.Errorf("%s: the replaced unit is not back", tc.name)
		}
	}
}

// The record is ctl's to write, and gc and its script read it: a change of its
// form in one place alone fails here.
func TestRemoveUnit_ReadsWhatCtlRecorded(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	run := systemdHarness(t, root, "example-path")
	label := "rhumb.node-1.example-path-01"
	unit := filepath.Join(root, label+".service")
	writeGoldenInput(t, unit, []byte("theirs"), 0o600)
	wants := filepath.Join(root, "multi-user.target.wants")
	if err := os.Mkdir(wants, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(unit, filepath.Join(wants, label+".service")); err != nil {
		t.Fatal(err)
	}
	if calls, err := run("install", false); err != nil {
		t.Fatalf("install: %v %s", err, calls)
	}
	if bundle, err := markedBundle(unit, Scan{Tool: DefaultTool}.mark()); err != nil || bundle != root {
		t.Fatalf("the unit names %q, %v", bundle, err)
	}
	l := Leftover{Path: unit, Label: label, Bundle: root}
	if record, err := openRecord(l); err != nil || record != recordPath(unit) {
		t.Fatalf("gc reads the record as %q, %v", record, err)
	}
	fakes := `systemctl() { case $1 in is-enabled) echo enabled ;; *) echo "systemctl $*" ;; esac; }
stat() { /usr/bin/stat -c "$2" "$3" 2>/dev/null || /usr/bin/stat -f %u:%g:%Lp "$3"; }
sha256sum() { shasum -a 256; }
`
	name := label + ".service"
	want := "systemctl disable --now " + name + "\nsystemctl daemon-reload\nsystemctl enable " + name + "\nsystemctl start " + name + "\n"
	if out, err := runShell(t, fakes+removeUnit(l), nil); err != nil || out != want || readString(t, unit) != "theirs" || exists(recordPath(unit)) {
		t.Errorf("%v\n%s\nwant:\n%s", err, out, want)
	}
}

// One entry that cannot be read hides no other, and is reported.
func TestLeftovers_GoesOnPastWhatItCannotRead(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads every file")
	}
	root, home := t.TempDir(), t.TempDir()
	for _, dir := range []string{filepath.Join(root, unitRoot), filepath.Join(home, agentDir), filepath.Join(home, ".local", "bin")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	unit, plist := filepath.Join(root, unitRoot, "rhumb.a.service"), filepath.Join(home, agentDir, "rhumb.a.plist")
	writeGoldenInput(t, unit, nil, 0)
	writeGoldenInput(t, plist, nil, 0)
	for _, broken := range []string{filepath.Join(root, unitRoot, "rhumb.b.service"), filepath.Join(home, agentDir, "rhumb.b.plist")} {
		if err := os.Symlink("/nonexistent", broken); err != nil {
			t.Fatal(err)
		}
	}
	shim := filepath.Join(home, ".local", "bin", "example")
	writeGoldenInput(t, shim, []byte("#!/bin/sh\n# rhumb-bundle: "+filepath.Join(home, "gone")+"\n"), 0o755)
	got, err := Scan{Root: root, Home: home}.Leftovers()
	if len(got) != 1 || got[0].Path != shim {
		t.Errorf("got %+v", got)
	}
	if err == nil || !strings.Contains(err.Error(), unit) || !strings.Contains(err.Error(), plist) || strings.Contains(err.Error(), "rhumb.b") {
		t.Errorf("got %v", err)
	}
}
