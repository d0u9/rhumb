package deploy

import (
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

// build makes a bundle that declares version and carries config.
func (h *downloadHost) build(version, config string) string {
	h.t.Helper()
	writeGoldenInput(h.t, filepath.Join(h.defs, "example-client.yaml"), []byte(`binary:
  name: example-client
  release:
    version: "`+version+`"
    url: https://example.test/client-{version}.tar.gz
    targets: {darwin/arm64: darwin}
command: ['{bin}/example-client']
`), 0o600)
	writeGoldenInput(h.t, filepath.Join(h.src, "config.json"), []byte(config), 0o600)
	dst := filepath.Join(h.t.TempDir(), "bundle")
	if err := Build(h.src, dst, Options{Services: h.defs, Platform: "darwin/arm64"}); err != nil {
		h.t.Fatal(err)
	}
	return dst
}

func (h *downloadHost) install(dst string) (string, error) {
	h.t.Helper()
	return ctlRun(h.t, dst, h.env, "install", "--accept-external-storage")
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
	h := newDownloadHost(t)
	h.serve("1.0.0")
	if out, err := h.install(h.build("1.0.0", "one")); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	h.check("1.0.0", "one")
}

func TestHostDownload_FailureChangesNothing(t *testing.T) {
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
