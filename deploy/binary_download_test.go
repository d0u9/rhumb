package deploy

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
)

// downloadHost is a machine whose ctl downloads the program: releases are
// served from a directory by a stand-in for curl.
type downloadHost struct {
	t                                 *testing.T
	src, defs, served, installed, bin string
	env                               []string
	// github makes the release a GitHub one; carried is a program the
	// bundle carries instead.
	github, carried string
}

func newDownloadHost(t *testing.T) *downloadHost {
	t.Helper()
	root := t.TempDir()
	h := &downloadHost{t: t, src: writeExport(t), defs: t.TempDir(), served: filepath.Join(root, "served"), installed: filepath.Join(root, "installed")}
	h.bin = filepath.Join(h.installed, "mnt", "bin", "example-client")
	manifest := filepath.Join(h.src, bundle.ManifestFile)
	writeGoldenInput(t, manifest, []byte(readString(t, manifest)+"dir: "+h.installed+"\n"), 0o600)
	tools := filepath.Join(root, "tools")
	for _, dir := range []string{h.served, tools} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeGoldenInput(t, filepath.Join(tools, "curl"), []byte(`#!/bin/sh
out= url=
while [ $# -gt 0 ]; do
	case $1 in
	-o) out=$2; shift ;;
	https://*) url=$1 ;;
	esac
	shift
done
[ -n "$out" ] || exec cat "$SERVED/${url##*/}"
exec cp "$SERVED/${url##*/}" "$out"
`), 0o755)
	h.env = []string{"PATH=" + tools + ":" + os.Getenv("PATH"), "SERVED=" + h.served}
	return h
}

// serve publishes version, whose program prints it.
func (h *downloadHost) serve(version string) {
	h.t.Helper()
	dir := h.t.TempDir()
	writeGoldenInput(h.t, filepath.Join(dir, "example-client"), []byte("#!/bin/sh\necho "+version+"\n"), 0o755)
	archive := filepath.Join(h.served, "client-"+version+".tar.gz")
	if out, err := exec.Command("tar", "-czf", archive, "-C", dir, "example-client").CombinedOutput(); err != nil {
		h.t.Fatalf("tar: %v\n%s", err, out)
	}
}

// tag publishes the tag of the latest release.
func (h *downloadHost) tag(tag string) {
	h.t.Helper()
	writeGoldenInput(h.t, filepath.Join(h.served, "latest"), []byte(`{"tag_name": "`+tag+`"}`), 0o600)
}

// build makes a bundle that declares version and carries config.
func (h *downloadHost) build(version, config string) string {
	h.t.Helper()
	github := ""
	if h.github != "" {
		github = "\n    github: " + h.github
	}
	writeGoldenInput(h.t, filepath.Join(h.defs, "example-client.yaml"), []byte(`binary:
  name: example-client
  release:`+github+`
    version: "`+version+`"
    url: https://example.test/client-{version}.tar.gz
    targets: {darwin/arm64: darwin}
command: ['{bin}/example-client']
`), 0o600)
	writeGoldenInput(h.t, filepath.Join(h.src, "config.json"), []byte(config), 0o600)
	dst := filepath.Join(h.t.TempDir(), "bundle")
	if err := Build(defined(h.t, h.src, h.defs), dst, Options{Platform: "darwin/arm64", Binary: h.carried}); err != nil {
		h.t.Fatal(err)
	}
	return dst
}

func (h *downloadHost) install(dst string) (string, error) {
	h.t.Helper()
	return ctlRun(h.t, dst, h.env, "install", "--accept-external-storage")
}

func (h *downloadHost) mustInstall(dst string) {
	h.t.Helper()
	if out, err := h.install(dst); err != nil {
		h.t.Fatalf("install: %v\n%s", err, out)
	}
}

// slot is the version a file of .rhumb-bin/ prints, or "" without one.
func (h *downloadHost) slot(name string) string {
	h.t.Helper()
	out, err := exec.Command(filepath.Join(h.installed, ".rhumb-bin", name)).CombinedOutput()
	if errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	if err != nil {
		h.t.Fatalf("%s: %v", name, err)
	}
	return strings.TrimSpace(string(out))
}

// check compares the version of the program in use and the configuration.
func (h *downloadHost) check(version, config string) {
	h.t.Helper()
	out, err := exec.Command(h.bin).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != version {
		h.t.Errorf("program in use: %q, %v; want %s", out, err, version)
	}
	if got := readString(h.t, filepath.Join(h.installed, "mnt", "config.json")); got != config {
		h.t.Errorf("configuration in use: %q, want %q", got, config)
	}
}

func TestHostDownload_FirstInstallFetchesTheProgram(t *testing.T) {
	t.Parallel()
	h := newDownloadHost(t)
	h.serve("1.0.0")
	if out, err := h.install(h.build("1.0.0", "one")); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	h.check("1.0.0", "one")
}

func TestHostDownload_FailureChangesNothing(t *testing.T) {
	t.Parallel()
	for name, archive := range map[string][]byte{"unreachable": nil, "damaged": []byte("not an archive")} {
		t.Run(name, func(t *testing.T) {
			h := newDownloadHost(t)
			h.serve("1.0.0")
			if archive != nil {
				writeGoldenInput(t, filepath.Join(h.served, "client-1.1.0.tar.gz"), archive, 0o600)
			}
			if out, err := h.install(h.build("1.0.0", "one")); err != nil {
				t.Fatalf("install: %v\n%s", err, out)
			}
			// Without the program install has to download it.
			if err := os.Remove(h.bin); err != nil {
				t.Fatal(err)
			}
			if out, err := h.install(h.build("1.1.0", "two")); err == nil {
				t.Fatalf("installed a failed download:\n%s", out)
			}
			if got := readString(t, filepath.Join(h.installed, "mnt", "config.json")); got != "one" {
				t.Errorf("a failed download replaced the configuration: %q", got)
			}
			if _, err := os.Lstat(h.bin); !os.IsNotExist(err) {
				t.Errorf("a failed download left a program: %v", err)
			}
		})
	}
}

func TestHostDownload_SameVersionInstallsOffline(t *testing.T) {
	t.Parallel()
	h := newDownloadHost(t)
	h.serve("1.0.0")
	if out, err := h.install(h.build("1.0.0", "one")); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	if err := os.RemoveAll(h.served); err != nil {
		t.Fatal(err)
	}
	if out, err := h.install(h.build("1.0.0", "two")); err != nil {
		t.Fatalf("install without a network: %v\n%s", err, out)
	}
	h.check("1.0.0", "two")
}

func TestHostDownload_ChangedVersionReplacesTheProgram(t *testing.T) {
	t.Parallel()
	h := newDownloadHost(t)
	h.serve("1.0.0")
	h.serve("1.1.0")
	h.mustInstall(h.build("1.0.0", "one"))
	h.mustInstall(h.build("1.1.0", "two"))
	h.check("1.1.0", "two")
	if got := h.slot("previous"); got != "1.0.0" {
		t.Errorf("previous = %q", got)
	}
	// The replaced program is at hand, so going back needs no network.
	if err := os.RemoveAll(h.served); err != nil {
		t.Fatal(err)
	}
	h.mustInstall(h.build("1.0.0", "three"))
	h.check("1.0.0", "three")
}

func TestHostDownload_FailedUpgradeKeepsProgramAndConfiguration(t *testing.T) {
	t.Parallel()
	for name, archive := range map[string][]byte{"unreachable": nil, "damaged": []byte("not an archive")} {
		t.Run(name, func(t *testing.T) {
			h := newDownloadHost(t)
			h.serve("1.0.0")
			if archive != nil {
				writeGoldenInput(t, filepath.Join(h.served, "client-1.1.0.tar.gz"), archive, 0o600)
			}
			h.mustInstall(h.build("1.0.0", "one"))
			if out, err := h.install(h.build("1.1.0", "two")); err == nil || !strings.Contains(out, "the program in use is unchanged") {
				t.Fatalf("failed upgrade: %v\n%s", err, out)
			}
			h.check("1.0.0", "one")
		})
	}
}

func TestHostDownload_RefusesAProgramItDidNotInstall(t *testing.T) {
	t.Parallel()
	h := newDownloadHost(t)
	h.serve("1.0.0")
	h.serve("1.1.0")
	h.mustInstall(h.build("1.0.0", "one"))
	writeGoldenInput(t, h.bin, []byte("#!/bin/sh\necho local\n"), 0o755)
	if out, err := h.install(h.build("1.1.0", "two")); err == nil || !strings.Contains(out, h.bin) {
		t.Fatalf("replaced a changed program: %v\n%s", err, out)
	}
	h.check("local", "one")
}

func TestHostDownload_LatestKeepsWhatIsInstalled(t *testing.T) {
	t.Parallel()
	h := newDownloadHost(t)
	h.github = "example/client"
	h.serve("1.0.0")
	h.serve("1.1.0")
	h.tag("v1.0.0")
	h.mustInstall(h.build("latest", "one"))
	h.tag("v1.1.0")
	h.mustInstall(h.build("latest", "two"))
	h.check("1.0.0", "two")
}

func TestHostDownload_LatestRefusesAnUnsafeTag(t *testing.T) {
	t.Parallel()
	for _, tag := range []string{"v1/../2", "v1;true", "1.0.0", ""} {
		h := newDownloadHost(t)
		h.github = "example/client"
		h.tag(tag)
		if out, err := h.install(h.build("latest", "one")); err == nil || !strings.Contains(out, "cannot look up") {
			t.Errorf("tag %q: %v\n%s", tag, err, out)
		}
	}
}

// A bundle that carries its program and one that downloads it replace each
// other's, and either way the old program is kept or can be built again.
func TestHostDownload_AlternatesWithACarriedProgram(t *testing.T) {
	t.Parallel()
	h := newDownloadHost(t)
	h.serve("1.0.0")
	h.mustInstall(h.build("1.0.0", "one"))
	h.carried = filepath.Join(t.TempDir(), "example-client")
	writeGoldenInput(t, h.carried, []byte("#!/bin/sh\necho carried\n"), 0o755)
	h.mustInstall(h.build("1.0.0", "two"))
	h.check("carried", "two")
	h.carried = ""
	h.mustInstall(h.build("1.0.0", "three"))
	h.check("1.0.0", "three")
	if got := h.slot("previous"); got != "carried" {
		t.Errorf("previous = %q", got)
	}
}

// An install that stops around the replacement leaves a program in use, the
// other one at hand, and is finished by the next install.
func TestHostDownload_InterruptedReplacementRecovers(t *testing.T) {
	t.Parallel()
	const replace = `	mv -f "$PUBLISH_TMP" "$TARGET"` + "\n"
	for name, c := range map[string]struct{ stop, inUse string }{
		"before": {"	exit 9\n" + replace, "1.0.0"},
		"after":  {replace + "	exit 9\n", "1.1.0"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newDownloadHost(t)
			h.serve("1.0.0")
			h.serve("1.1.0")
			h.mustInstall(h.build("1.0.0", "one"))
			dst := h.build("1.1.0", "two")
			ctl := filepath.Join(dst, "ctl")
			whole := readString(t, ctl)
			if strings.Count(whole, replace) != 1 {
				t.Fatal("ctl replaces the program somewhere else")
			}
			writeGoldenInput(t, ctl, []byte(strings.Replace(whole, replace, c.stop, 1)), 0o755)
			if out, err := h.install(dst); err == nil {
				t.Fatalf("the interruption did not happen:\n%s", out)
			}
			h.check(c.inUse, "two")
			writeGoldenInput(t, ctl, []byte(whole), 0o755)
			h.mustInstall(dst)
			h.check("1.1.0", "two")
			if got := h.slot("previous"); got != "1.0.0" {
				t.Errorf("previous = %q", got)
			}
		})
	}
}

// ctl runs a bin command of dst.
func (h *downloadHost) ctl(dst string, args ...string) (string, error) {
	h.t.Helper()
	return ctlRun(h.t, dst, h.env, append([]string{"bin"}, args...)...)
}

func (h *downloadHost) status(dst, want string) {
	h.t.Helper()
	if out, err := h.ctl(dst, "status"); err != nil || strings.Join(strings.Split(strings.TrimSpace(out), "\n"), ", ") != want {
		h.t.Errorf("status: %v\n%s\nwant %s", err, out, want)
	}
}

func TestHostBin_DownloadThenInstallThenRollBack(t *testing.T) {
	t.Parallel()
	h := newDownloadHost(t)
	h.github = "example/client"
	h.serve("1.0.0")
	h.serve("1.1.0")
	h.tag("v1.0.0")
	dst := h.build("latest", "one")
	h.status(dst, "declared: latest, installed: none, downloaded: none, previous: none")
	if _, err := os.Stat(h.installed); !os.IsNotExist(err) {
		t.Errorf("status created the instance: %v", err)
	}
	h.mustInstall(dst)

	h.tag("v1.1.0")
	if out, err := h.ctl(h.installed, "download"); err != nil {
		t.Fatalf("download: %v\n%s", err, out)
	}
	h.check("1.0.0", "one")
	h.status(h.installed, "declared: latest, installed: 1.0.0, downloaded: 1.1.0, previous: none")
	if out, err := h.ctl(h.installed, "download"); err != nil || !strings.Contains(out, "already here") {
		t.Errorf("second download: %v\n%s", err, out)
	}

	h.mustInstall(h.installed)
	h.check("1.1.0", "one")
	h.status(h.installed, "declared: latest, installed: 1.1.0, downloaded: none, previous: 1.0.0")

	if err := os.RemoveAll(h.served); err != nil {
		t.Fatal(err)
	}
	if out, err := h.ctl(h.installed, "rollback"); err != nil || !strings.Contains(out, "./ctl reload") {
		t.Fatalf("rollback: %v\n%s", err, out)
	}
	h.check("1.0.0", "one")
	h.status(h.installed, "declared: latest, installed: 1.0.0, downloaded: none, previous: 1.1.0")
}

// A download can precede the first install, and a rollback keeps a program
// that is downloaded and not yet installed.
func TestHostBin_DownloadedProgramWaits(t *testing.T) {
	t.Parallel()
	h := newDownloadHost(t)
	for _, v := range []string{"1.0.0", "1.1.0", "1.2.0"} {
		h.serve(v)
	}
	first := h.build("1.0.0", "one")
	if out, err := h.ctl(first, "download"); err != nil {
		t.Fatalf("download: %v\n%s", err, out)
	}
	if _, err := os.Stat(h.bin); !os.IsNotExist(err) {
		t.Errorf("download installed the program: %v", err)
	}
	h.mustInstall(first)
	h.mustInstall(h.build("1.1.0", "one"))
	third := h.build("1.2.0", "one")
	for _, command := range []string{"download", "rollback"} {
		if out, err := h.ctl(third, command); err != nil {
			t.Fatalf("%s: %v\n%s", command, err, out)
		}
	}
	h.status(third, "declared: 1.2.0, installed: 1.0.0, downloaded: 1.2.0, previous: 1.1.0")
}

func TestHostBin_FailuresChangeNothing(t *testing.T) {
	t.Parallel()
	h := newDownloadHost(t)
	h.serve("1.0.0")
	h.mustInstall(h.build("1.0.0", "one"))
	dst := h.build("1.1.0", "two")
	for command, want := range map[string]string{"download": "downloading example-client 1.1.0 failed", "rollback": "no previous example-client"} {
		if out, err := h.ctl(dst, command); err == nil || !strings.Contains(out, want) {
			t.Errorf("%s: %v\n%s", command, err, out)
		}
	}
	h.check("1.0.0", "one")
	writeGoldenInput(t, h.bin, []byte("#!/bin/sh\necho local\n"), 0o755)
	h.status(dst, "declared: 1.1.0, installed: not recorded by ctl, or changed since, downloaded: none, previous: none")
}

func TestHostBin_Usage(t *testing.T) {
	t.Parallel()
	h := newDownloadHost(t)
	dst := h.build("1.0.0", "one")
	for _, args := range [][]string{nil, {"help"}, {"--help"}, {"download", "--help"}} {
		if out, err := h.ctl(dst, args...); err != nil || !strings.HasPrefix(out, "usage: ./ctl bin COMMAND") {
			t.Errorf("bin %q: %v\n%s", args, err, out)
		}
	}
	for want, args := range map[string][]string{"no command downlaod": {"downlaod"}, "takes no arguments": {"download", "1.0.0"}} {
		if out, err := h.ctl(dst, args...); err == nil || !strings.Contains(out, want) {
			t.Errorf("bin %q: %v\n%s", args, err, out)
		}
	}
	if out, _ := ctlRun(t, dst, h.env, "help"); !strings.Contains(out, "./ctl bin") {
		t.Errorf("ctl does not list bin:\n%s", out)
	}
	h.carried = filepath.Join(t.TempDir(), "example-client")
	writeGoldenInput(t, h.carried, []byte("#!/bin/sh\n"), 0o755)
	if strings.Contains(readString(t, filepath.Join(h.build("1.0.0", "one"), "ctl")), "bin_main") {
		t.Error("a bundle that carries its program has the bin commands")
	}
}

// On macOS install starts and restarts nothing, so it names the command that
// puts the new files in use: start for a stopped service, reload for a running one.
func TestHostInstall_NamesTheCommandThatRunsIt(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ launchctl, want, not string }{
		{"exit 1", "./ctl start", "./ctl reload"},
		{"exit 0", "./ctl reload", "./ctl start"},
	} {
		h := newDownloadHost(t)
		h.serve("1.0.0")
		writeGoldenInput(t, filepath.Join(filepath.Dir(h.served), "tools", "launchctl"), []byte("#!/bin/sh\n"+c.launchctl+"\n"), 0o755)
		out, err := h.install(h.build("1.0.0", "one"))
		if err != nil || !strings.Contains(out, c.want) || strings.Contains(out, c.not) {
			t.Errorf("launchctl %q: %v\n%s", c.launchctl, err, out)
		}
	}
}
