package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// Whoever has ctl run as root may own the bundle; nobody else may, nor write to it.
func TestSystemdUnpackedBundle(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "b")
	src := goldenSrc(t, goldenCase{service: "example-apt", platform: "linux/amd64"})
	defined(t, src, goldenDefs(t))
	if err := Build(installedIn(t, src, t.TempDir()), dst, Options{Platform: "linux/amd64"}); err != nil {
		t.Fatal(err)
	}
	ctl := readString(t, filepath.Join(dst, "ctl"))
	_, rest, _ := strings.Cut(ctl, "\n# unsafe_in OWNER")
	check, _, found := strings.Cut(rest, "\nas_root() {")
	if !found {
		t.Fatal("ctl has no check of the unpacked bundle")
	}
	_, rest, _ = strings.Cut(ctl, "\nquoted() {")
	quoted, _, found := strings.Cut(rest, "\n}\n")
	if !found {
		t.Fatal("ctl does not quote what it prints to be pasted")
	}
	if runtime.GOOS == "darwin" {
		// Its find writes "any of these bits" another way.
		check = strings.ReplaceAll(check, "-perm /022", "-perm +022")
	}
	const start = "set -eu\nfail_file() { echo \"failed: $1\" >&2; exit 1; }\nstat() { case $2 in %u) id -u ;; *) echo bob ;; esac; }\n#"
	me := strconv.Itoa(os.Getuid())
	for _, tc := range []struct {
		name, uid, dir string // no uid when nobody ran sudo
		change         func(bundle string) error
		want           string
	}{
		{"the caller's own", me, "/srv/app", nil, ""},
		{"a file others can write to", me, "/srv/app", func(b string) error { return os.Chmod(filepath.Join(b, "etc", "app.conf"), 0o620) }, "app.conf can be written by users other than its owner.\nLook at what is in it, then, as root:\nRUN  chmod -R go-w "},
		{"a link", me, "/srv/app", func(b string) error { return os.Symlink("app.conf", filepath.Join(b, "etc", "link")) }, "link is a symbolic link, and a bundle has none. Export it again.\n"},
		{"another user's", "54321", "/srv/app", nil, "bundle belongs to bob, and not to root or alice.\nLook at what is in it, then, as root:\nRUN  chown -R alice "},
		{"a user's, run by root itself", "", "/srv/app", nil, "bundle belongs to bob, and not to root.\nLook at what is in it, then, as root:\nRUN  chown -R root "},
		{"where it is installed", "54321", "", nil, ""},
	} {
		if os.Getuid() == 0 && strings.Contains(tc.want, "belongs to") {
			continue // the test's files are root's
		}
		caller := "alice"
		if tc.uid == "" {
			caller = ""
		}
		here := filepath.Join(t.TempDir(), "alice's bundle")
		if err := os.MkdirAll(filepath.Join(here, "etc"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeGoldenInput(t, filepath.Join(here, "etc", "app.conf"), []byte("x"), 0o600)
		if tc.change != nil {
			if err := tc.change(here); err != nil {
				t.Fatal(err)
			}
		}
		dir := tc.dir
		if dir == "" {
			dir = here
		}
		cmd := exec.Command("/bin/sh", "-c", "quoted() {"+quoted+"\n}\n"+start+check+"\ncheck_unpacked\n")
		cmd.Env = append(os.Environ(), "HERE="+here, "DIR="+dir, "CALLER="+caller, "CALLER_UID="+tc.uid)
		out, err := cmd.CombinedOutput()
		if tc.want == "" {
			if err != nil || len(out) != 0 {
				t.Errorf("%s: %v\n%s", tc.name, err, out)
			}
		} else if err == nil || !strings.Contains(string(out), tc.want) {
			t.Errorf("%s: %v\n%s", tc.name, err, out)
		} else if _, command, ok := strings.Cut(string(out), "RUN  "); ok {
			// The path is one word of the command, as it is.
			words, err := exec.Command("/bin/sh", "-c", "chmod() { printf %s \"$3\"; }; chown() { chmod \"$@\"; }; "+command).Output()
			if err != nil || string(words) != here {
				t.Errorf("%s: the command names %q, want %q: %v", tc.name, words, here, err)
			}
		}
	}
}
