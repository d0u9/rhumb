package deploy

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeLaunchctl is a launchd whose jobs are files under $HOME, which has to be
// one testHome made: no test reaches the service manager of the machine it runs
// on, or its login items. A file "job" there is what it prints of a loaded job,
// which runs without one.
const fakeLaunchctl = `#!/bin/sh
state="$HOME/.fake-launchd"
label=${2##*/}
if [ ! -d "$state" ]; then [ "$1" = print ] && exit 1; echo "launchctl $1 outside a test home" >&2; exit 99; fi
case $1 in print | print-disabled) ;; bootstrap) echo "$1 ${3##*/}" >>"$HOME/calls" ;; *) echo "$1 $label" >>"$HOME/calls" ;; esac
case $1 in
print)
	[ -f "$state/$label.loaded" ] || exit 1
	# A kickstart held back shows for one look.
	if [ -f "$state/held" ]; then rm "$state/held"; printf '\tstate = spawn scheduled\n\truns = 0\n\tlast exit code = 0\n'; exit; fi
	if [ -f "$HOME/job" ]; then cat "$HOME/job"; else printf '\tstate = running\n\tpid = 1\n'; fi
	printf '\truns = %s\n' "$(cat "$state/runs" 2>/dev/null || echo 0)" ;;
print-disabled) for f in "$state"/*.disabled; do [ ! -e "$f" ] || printf '\t"%s" => disabled\n' "$(basename "$f" .disabled)"; done ;;
bootstrap)
	[ -f "$3" ] || exit 5
	label=$(basename "$3" .plist)
	[ ! -e "$state/$label.disabled" ] && [ ! -e "$state/$label.loaded" ] || exit 5
	cp "$3" "$state/$label.loaded" ;;
# The real one may call it an error that the program is still stopping.
bootout) rm "$state/$label.loaded"; [ ! -f "$HOME/slow" ] || exit 36 ;;
enable) rm -f "$state/$label.disabled" ;;
disable) : >"$state/$label.disabled" ;;
kickstart) [ -f "$state/$label.loaded" ] || exit 1; [ -f "$HOME/never" ] || echo $(($(cat "$state/runs" 2>/dev/null || echo 0) + 1)) >"$state/runs"; [ ! -f "$HOME/hold" ] || : >"$state/held"; [ ! -f "$HOME/gone" ] || rm "$state/$label.loaded" ;;
*) exit 99 ;;
esac
`

// dockerRuns begins a fake docker: a container ctl asks about runs, and has not
// started again, and an image runs its program as an ordinary user, or as IMAGE_USER.
const dockerRuns = `#!/bin/sh
case "$*" in *State.Status*) echo running 0 0/1; exit ;; *Config.User*) echo "${IMAGE_USER-1000}"; exit ;; esac
`

// fakeStat answers the BSD form of stat that a launchd ctl uses, where the
// machine has another.
const fakeStat = `#!/bin/sh
for real in /usr/bin/stat /bin/stat; do [ ! -x "$real" ] || break; done
[ "$1" = -f ] || exec "$real" "$@"
exec "$real" -c '%u:%g:%a' "$3"
`

// fakeUname has the containers of every machine run under its own kernel.
const fakeUname = `#!/bin/sh
for real in /usr/bin/uname /bin/uname; do [ ! -x "$real" ] || break; done
[ "$*" = -s ] || exec "$real" "$@"
echo Linux
`

// digestShell has a ctl for Linux take its digests on any machine.
const digestShell = `sha256sum() { if command -v shasum >/dev/null 2>&1; then shasum -a 256 "$@"; else command sha256sum "$@"; fi; }`

// real is the machine's own program called name, whatever stands before it on PATH.
func real(name string) string {
	for _, dir := range []string{"/usr/bin/", "/bin/"} {
		if _, err := os.Stat(dir + name); err == nil {
			return dir + name
		}
	}
	return name
}

// The tests install launchd bundles for darwin/arm64 on any machine, so a
// launchctl of their own stands first on PATH, and elsewhere a sysctl that tells
// of such a Mac. uname says Linux of the machine a container runs on. sleep takes no time: ctl watches what it starts.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "rhumb-fakes-")
	if err != nil {
		panic(err)
	}
	fakes := map[string]string{"launchctl": fakeLaunchctl, "sleep": "#!/bin/sh\n", "uname": fakeUname}
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		fakes["sysctl"] = "#!/bin/sh\necho 1\n"
	}
	if runtime.GOOS != "darwin" {
		fakes["stat"] = fakeStat
	}
	for name, body := range fakes {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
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

var testHomes sync.Map

// testHome is the home directory of whoever runs ctl in t, always the same one.
func testHome(t *testing.T) string {
	t.Helper()
	if home, ok := testHomes.Load(t); ok {
		return home.(string)
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(home, ".fake-launchd"), 0o700); err != nil {
		t.Fatal(err)
	}
	testHomes.Store(t, home)
	t.Cleanup(func() { testHomes.Delete(t) })
	return home
}

// ctlIn runs verbs of dst's ctl for whoever has home, approving host changes.
func ctlIn(t *testing.T, dst, home string) func(verb string, wantOK bool) {
	t.Helper()
	home, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".fake-launchd"), 0o700); err != nil {
		t.Fatal(err)
	}
	return func(verb string, wantOK bool) {
		t.Helper()
		if out, err := ctlRun(t, dst, []string{"HOME=" + home}, verb, "--yes"); (err == nil) != wantOK {
			t.Fatalf("%s: %v\n%s", verb, err, out)
		}
	}
}

// asRoot is env, whose last entry is its PATH, for a ctl that this user has run as
// root through sudo. What is given back to them, or run as them, is this same user's.
func asRoot(t *testing.T, env ...string) []string {
	t.Helper()
	bin := t.TempDir()
	writeGoldenInput(t, filepath.Join(bin, "id"), []byte("#!/bin/sh\nif [ \"$*\" = -u ]; then echo 0; else exec "+real("id")+" \"$@\"; fi\n"), 0o755)
	writeGoldenInput(t, filepath.Join(bin, "sudo"), []byte("#!/bin/sh\nshift 4\nexec \"$@\"\n"), 0o755)
	last := len(env) - 1
	env[last] = strings.Replace(env[last], "PATH=", "PATH="+bin+":", 1)
	return append(env, "SUDO_USER=alice", "SUDO_UID="+strconv.Itoa(os.Getuid()), "SUDO_GID="+strconv.Itoa(os.Getgid()))
}
