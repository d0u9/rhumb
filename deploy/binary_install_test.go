package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/hostprogram"
)

func TestHostInstallKeepsExistingExecutable(t *testing.T) {
	src, defs, root := writeExport(t), t.TempDir(), t.TempDir()
	dst, installed := filepath.Join(root, "bundle"), filepath.Join(root, "installed")
	manifest := filepath.Join(src, bundle.ManifestFile)
	writeGoldenInput(t, manifest, []byte(readString(t, manifest)+"dir: "+installed+"\n"), 0o600)
	binary := filepath.Join(installed, "mnt", "bin", "example-client")
	writeGoldenInput(t, filepath.Join(defs, "example-client.yaml"), []byte("binary:\n  name: example-client\n  path: "+binary+"\ncommand: ['{bin}/example-client']\n"), 0o600)
	if err := Build(defined(t, src, defs), dst, Options{Platform: "darwin/arm64"}); err != nil {
		t.Fatal(err)
	}
	oldConf := filepath.Join(installed, "mnt", "config.json")
	if err := os.MkdirAll(filepath.Dir(oldConf), 0o700); err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, filepath.Join(installed, HostManagedFile), []byte("mnt/config.json\n"), 0600)
	writeGoldenInput(t, oldConf, []byte("previous config"), 0o600)
	if out, err := ctlRun(t, dst, nil, "install", "--accept-external-storage"); err == nil || !strings.Contains(out, binary) {
		t.Fatalf("missing binary: %v\n%s", err, out)
	}
	if readString(t, oldConf) != "previous config" {
		t.Fatal("missing executable changed config")
	}
	if _, err := os.Stat(filepath.Join(installed, "ctl")); !os.IsNotExist(err) {
		t.Fatalf("missing executable copied ctl: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(binary), 0o700); err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, binary, []byte("#!/bin/sh\nexit 0\n"), 0o755)
	referent := binary + ".v1"
	if err := os.Rename(binary, referent); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Base(referent), binary); err != nil {
		t.Fatal(err)
	}
	if err := Build(defined(t, src, defs), installed, Options{Platform: "darwin/arm64"}); err == nil {
		t.Fatal("allowed rebuild over the installed executable")
	}
	before, err := os.Stat(binary)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := ctlRun(t, dst, nil, "install", "--accept-external-storage"); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	after, err := os.Stat(binary)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("binary was replaced: %v", err)
	}
	if readString(t, oldConf) == "previous config" {
		t.Fatal("config was not installed")
	}
	payload := filepath.Join(dst, "mnt", "bin", "example-client.gz")
	writeGoldenInput(t, payload, []byte("corrupt gzip payload"), 0o600)
	writeGoldenInput(t, oldConf, []byte("previous config"), 0o600)
	if out, err := ctlRun(t, dst, nil, "install", "--accept-external-storage"); err == nil {
		t.Fatalf("corrupt payload was installed: %s", out)
	}
	if got, err := os.Stat(binary); err != nil || !os.SameFile(before, got) || readString(t, oldConf) != "previous config" {
		t.Fatalf("corrupt payload changed the installation: %v", err)
	}
	replacement := filepath.Join(root, "replacement")
	writeGoldenInput(t, replacement, []byte("#!/bin/sh\nexit 3\n"), 0o755)
	if err := gzipBinary(replacement, payload); err != nil {
		t.Fatal(err)
	}
	if out, err := ctlRun(t, dst, nil, "install", "--accept-external-storage"); err == nil || !strings.Contains(out, "unmanaged") {
		t.Fatalf("unmanaged executable replaced: %v %s", err, out)
	}
	owned := filepath.Join(installed, HostManagedFile)
	writeGoldenInput(t, owned, []byte(readString(t, owned)+"mnt/bin/example-client.gz\n"), 0600)
	if out, err := ctlRun(t, dst, nil, "install", "--accept-external-storage"); err != nil {
		t.Fatalf("install compressed payload: %v\n%s", err, out)
	}
	if readString(t, binary) != readString(t, replacement) {
		t.Fatal("compressed executable was not installed")
	}
}

func TestHostInstallChecksPackageExecutable(t *testing.T) {
	svc := hostprogram.Service{Program: hostprogram.Program{Binary: hostprogram.Binary{Name: "missing-example-agent"}}}
	script := (packageSource{}).install(svc, "")
	cmd := exec.Command("sh", "-ec", script)
	cmd.Env = []string{"PATH=" + t.TempDir()}
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "did not provide executable") {
		t.Fatalf("install: %v %s", err, out)
	}
}

func TestHostForegroundKeepsStateInsideRuntimeAfterMove(t *testing.T) {
	src := writeExport(t)
	parent := t.TempDir()
	dst := filepath.Join(parent, "original")
	program := filepath.Join(parent, "example-client")
	writeGoldenInput(t, program, []byte(`#!/bin/sh
set -eu
test "$PWD" = "$HOME"
test "$2" = "${HOME%/var}/config.json"
test -r "$2"
test "$XDG_STATE_HOME" = "$HOME/state"
test "$XDG_CONFIG_HOME" = "$HOME/config"
test "$XDG_CACHE_HOME" = "$HOME/cache"
mkdir -p "$XDG_DATA_HOME"
printf 'saved' > "$XDG_DATA_HOME/result"
`), 0755)
	if err := Build(defined(t, src, testDefs), dst, Options{Platform: "darwin/arm64", Binary: program}); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(parent, "new location")
	if err := os.Rename(dst, moved); err != nil {
		t.Fatal(err)
	}
	if out, err := ctlRun(t, moved, []string{"HOME=" + parent}, "run"); err != nil {
		t.Fatalf("run: %v %s", err, out)
	}
	if got := readString(t, filepath.Join(moved, "mnt/var/share/result")); got != "saved" {
		t.Fatal(got)
	}
}
