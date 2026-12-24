package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/hostprogram"
)

// Only the disposable copy has an approval stub. Never run launchctl.
func mockLaunchd(t *testing.T, dst, home string) func(string, bool) {
	t.Helper()
	home, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dst, "ctl")
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	const entry = `case "${1:-}" in
install)`
	const stubs = `confirm_changes() { [ ! -f "$HOME/decline" ]; }
launchctl() {
	case "$1" in
		print) [ -f "$HOME/loaded" ] ;;
		bootstrap) [ -f "$3" ] && printf '%s\n' "$3" > "$HOME/loaded" ;;
		bootout) rm -f "$HOME/loaded" ;;
		*) exit 99 ;;
	esac
}
`
	// Simulate the macOS command interface in Linux test environments.
	helpers := stubs
	if runtime.GOOS == "linux" {
		helpers += `stat() { command stat -c '%u:%g:%a' "$3"; }
shasum() { sha256sum; }
`
	}
	if strings.Count(string(data), entry) != 1 {
		t.Fatal("missing ctl dispatch")
	}
	if err := os.WriteFile(file, []byte(strings.Replace(string(data), entry, helpers+entry, 1)), 0755); err != nil {
		t.Fatal(err)
	}
	return func(action string, wantOK bool) {
		t.Helper()
		cmd := exec.Command("/bin/sh", file, action)
		cmd.Env = append(os.Environ(), "HOME="+home)
		out, err := cmd.CombinedOutput()
		if (err == nil) != wantOK {
			t.Fatalf("%s: %v: %s", action, err, out)
		}
	}
}

func TestLaunchdRestoresForeignFilesAndRejectsEdits(t *testing.T) {
	dst, home := t.TempDir(), t.TempDir()
	if err := Build(defined(t, writeExport(t), testDefs), dst, Options{Platform: "darwin/arm64", Binary: "/bin/sh"}); err != nil {
		t.Fatal(err)
	}
	run := mockLaunchd(t, dst, home)
	const label = "rhumb.laptop.laptop-sea-01-ss-example-server-json-browser.plist"
	agent := filepath.Join(home, "Library", "LaunchAgents", label)
	session := filepath.Join(dst, label)
	if err := os.MkdirAll(filepath.Dir(agent), 0755); err != nil {
		t.Fatal(err)
	}
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(path, text string) {
		t.Helper()
		if b, err := os.ReadFile(path); err != nil || string(b) != text {
			t.Fatalf("want %q at %s: %v", text, path, err)
		}
	}
	write(agent, "original agent")
	write(session, "original session")
	decline := filepath.Join(home, "decline")
	write(decline, "no")
	run("enable", false)
	check(agent, "original agent")
	check(session, "original session")
	if err := os.Remove(decline); err != nil {
		t.Fatal(err)
	}
	run("start", true)
	check(agent, "original agent")
	run("enable", true)
	check(session, "original session")
	run("reload", true)
	run("disable", true)
	check(agent, "original agent")
	run("uninstall", true)
	check(session, "original session")
	check(agent, "original agent")
	run("enable", true)
	write(agent, "local edit")
	for _, action := range []string{"start", "disable", "enable", "uninstall"} {
		run(action, false)
		check(agent, "local edit")
	}
}

func TestLaunchdRejectsSymlinkBeforeStopping(t *testing.T) {
	dst, home := t.TempDir(), t.TempDir()
	if err := Build(defined(t, writeExport(t), testDefs), dst, Options{Platform: "darwin/arm64", Binary: "/bin/sh"}); err != nil {
		t.Fatal(err)
	}
	run := mockLaunchd(t, dst, home)
	run("start", true)
	if err := os.Symlink(dst, filepath.Join(home, "Library")); err != nil {
		t.Fatal(err)
	}
	run("enable", false)
	if err := os.Symlink(filepath.Join(home, "loaded"), filepath.Join(dst, "mnt", "var", "log", "out.log")); err != nil {
		t.Fatal(err)
	}
	run("reload", false)
	if _, err := os.Stat(filepath.Join(home, "loaded")); err != nil {
		t.Fatal("stopped before checking log links", err)
	}
}

func TestLaunchdRejectsPackages(t *testing.T) {
	svc := hostprogram.Service{Program: hostprogram.Program{Packages: map[string]hostprogram.SystemPackage{"demo": {}}}}
	if err := (launchdManager{}).check(bundle.Manifest{}, svc, "darwin"); err == nil || !strings.Contains(err.Error(), "packages") {
		t.Fatal(err)
	}
}

// A bundle rebuilt for another tool leaves the plist alone on link; whatever
// writes the plist next gives it the new key.
func TestLaunchdPlistKeyFollowsTheToolWhenWritten(t *testing.T) {
	for _, tc := range []struct{ setup, write []string }{
		{[]string{"enable"}, []string{"enable"}},
		{[]string{"enable"}, []string{"start"}},
		{[]string{"start"}, []string{"reload"}},
	} {
		t.Run(strings.Join(tc.setup, "+")+" then "+strings.Join(tc.write, "+"), func(t *testing.T) {
			dst, home, src := t.TempDir(), t.TempDir(), writeExport(t)
			build := func(tool string) func(string, bool) {
				t.Helper()
				if err := Build(defined(t, src, testDefs), dst, Options{Platform: "darwin/arm64", Binary: "/bin/sh", Tool: tool, LabelPrefix: "example"}); err != nil {
					t.Fatal(err)
				}
				return mockLaunchd(t, dst, home)
			}
			run := build("rhumb")
			for _, action := range tc.setup {
				run(action, true)
			}
			const label = "example.laptop.laptop-sea-01-ss-example-server-json-browser.plist"
			plist := filepath.Join(dst, label)
			if tc.setup[0] == "enable" {
				plist = filepath.Join(home, "Library", "LaunchAgents", label)
			}
			old, err := os.ReadFile(plist)
			if err != nil || !strings.Contains(string(old), "<key>RhumbBundle</key>") {
				t.Fatalf("first plist: %v\n%s", err, old)
			}
			run = build("example")
			run("link", true)
			if now, err := os.ReadFile(plist); err != nil || string(now) != string(old) {
				t.Fatalf("link changed the plist: %v", err)
			}
			for _, action := range tc.write {
				run(action, true)
			}
			now, err := os.ReadFile(plist)
			if err != nil || string(now) != strings.Replace(string(old), "RhumbBundle", "ExampleBundle", 1) {
				t.Fatalf("plist after %v: %v\n%s", tc.write, err, now)
			}
			run("uninstall", true)
			if _, err := os.Stat(plist); !os.IsNotExist(err) {
				t.Fatalf("uninstall left the plist: %v", err)
			}
		})
	}
}
