package deploy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
)

func TestHostInstallKeepsExistingExecutable(t *testing.T) {
	src, defs, root := writeExport(t), t.TempDir(), t.TempDir()
	dst, installed := filepath.Join(root, "bundle"), filepath.Join(root, "installed")
	manifest := filepath.Join(src, bundle.ManifestFile)
	writeGoldenInput(t, manifest, []byte(readString(t, manifest)+"dir: "+installed+"\n"), 0o600)
	binary := filepath.Join(installed, "bin", "example-client")
	writeGoldenInput(t, filepath.Join(defs, "example-client.yaml"), []byte("binary:\n  name: example-client\n  path: "+binary+"\ncommand: ['{bin}/example-client']\n"), 0o600)
	if err := Build(src, dst, Options{Services: defs, Platform: "darwin/arm64"}); err != nil {
		t.Fatal(err)
	}
	oldConf := filepath.Join(installed, "conf", "config.json")
	if err := os.MkdirAll(filepath.Dir(oldConf), 0o700); err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, oldConf, []byte("previous config"), 0o600)
	if out, err := ctlRun(t, dst, nil, "install"); err == nil || !strings.Contains(out, binary) {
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
	if err := Build(src, installed, Options{Services: defs, Platform: "darwin/arm64"}); err == nil {
		t.Fatal("allowed rebuild over the installed executable")
	}
	before, err := os.Stat(binary)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := ctlRun(t, dst, nil, "install"); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	after, err := os.Stat(binary)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("binary was replaced: %v", err)
	}
	if readString(t, oldConf) == "previous config" {
		t.Fatal("config was not installed")
	}
	payload := filepath.Join(dst, "bin", "example-client.gz")
	writeGoldenInput(t, payload, []byte("corrupt gzip payload"), 0o600)
	writeGoldenInput(t, oldConf, []byte("previous config"), 0o600)
	if out, err := ctlRun(t, dst, nil, "install"); err == nil {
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
	if out, err := ctlRun(t, dst, nil, "install"); err != nil {
		t.Fatalf("install compressed payload: %v\n%s", err, out)
	}
	if readString(t, binary) != readString(t, replacement) {
		t.Fatal("compressed executable was not installed")
	}
}

func TestHostInstallChecksAptExecutableBeforeCopy(t *testing.T) {
	src, defs, root := writeExport(t), t.TempDir(), t.TempDir()
	dst, installed := filepath.Join(root, "bundle"), filepath.Join(root, "installed")
	manifest := filepath.Join(src, bundle.ManifestFile)
	writeGoldenInput(t, manifest, []byte(readString(t, manifest)+"dir: "+installed+"\n"), 0o600)
	writeGoldenInput(t, filepath.Join(defs, "example-client.yaml"), []byte("binary: {name: rhumb-missing-example-agent, apt: example-package}\ncommand: ['{bin}/rhumb-missing-example-agent']\n"), 0o600)
	if err := Build(src, dst, Options{Services: defs, Platform: "darwin/arm64"}); err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, filepath.Join(root, "apt-get"), []byte("#!/bin/sh\nexit 0\n"), 0o755)
	env := []string{"PATH=" + root + ":" + os.Getenv("PATH")}
	if out, err := ctlRun(t, dst, env, "install"); err == nil || !strings.Contains(out, "did not provide executable") {
		t.Fatalf("install: %v %s", err, out)
	}
	if _, err := os.Stat(installed); !os.IsNotExist(err) {
		t.Fatalf("missing apt executable modified install directory: %v", err)
	}
}
