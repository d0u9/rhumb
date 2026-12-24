package deploy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
)

// Each test moves or copies an instance's whole directory, which holds its
// data in mnt/ and everything that manages it beside that.

func movedBundle(t *testing.T, root string) string {
	t.Helper()
	b := buildPlaced(t, filepath.Join(root, "app"), []string{"mnt/etc/app"})
	if log, err := ctlRun(t, b, installEnv(t), "install", "--accept-external-storage"); err != nil {
		t.Fatal(err, log)
	}
	return filepath.Join(root, "app")
}

func TestContainerDirectoryManagesItself(t *testing.T) {
	dir := movedBundle(t, t.TempDir())
	for _, name := range containerLayer {
		if name != "compose.check.yaml" && !exists(filepath.Join(dir, name)) {
			t.Errorf("%s is not in the instance's directory", name)
		}
	}
	data := filepath.Join(dir, "data", "db")
	writeGoldenInput(t, data, []byte("keep"), 0600)
	// The copy on another machine is the same tree at the same path.
	saved := dir + ".saved"
	if err := os.CopyFS(saved, os.DirFS(dir)); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(saved, dir); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if log, err := ctlRun(t, dir, installEnv(t), "install", "--accept-external-storage"); err != nil || strings.Contains(log, "starts empty") {
			t.Fatal(err, log)
		}
	}
	if readString(t, data) != "keep" {
		t.Fatal("data lost")
	}
}

func TestContainerMovedElsewhereIsRefusedUntilRebuilt(t *testing.T) {
	root := t.TempDir()
	dir := movedBundle(t, root)
	writeGoldenInput(t, filepath.Join(dir, "data", "db"), []byte("keep"), 0600)
	moved := filepath.Join(root, "moved")
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{"install", "stop"} {
		if log, err := ctlRun(t, moved, installEnv(t), verb, "--accept-external-storage"); err == nil || !strings.Contains(log, "Move it back") || exists(dir) {
			t.Fatal(verb, err, log)
		}
	}
	b := buildPlaced(t, moved, []string{"mnt/etc/other"})
	if log, err := ctlRun(t, b, installEnv(t), "install", "--accept-external-storage"); err != nil {
		t.Fatal(err, log)
	}
	if exists(filepath.Join(moved, "mnt/etc/app")) || readString(t, filepath.Join(moved, "data", "db")) != "keep" {
		t.Fatal("the record or the data did not move with the directory")
	}
}

func TestContainerLayerKeepsForeignFiles(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "files", "mine")
	if err := os.Mkdir(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, file, []byte("mine"), 0600)
	b := buildPlaced(t, dir, []string{"mnt/etc/app"})
	if log, err := ctlRun(t, b, installEnv(t), "install", "--accept-external-storage"); err == nil || readString(t, file) != "mine" {
		t.Fatal(err, log)
	}
	src := t.TempDir()
	writeGoldenInput(t, filepath.Join(src, "fa"), nil, 0600)
	writeGoldenInput(t, filepath.Join(src, bundle.ManifestFile), []byte(placedManifest(dir, []string{"files/x"})), 0600)
	if err := Build(src, filepath.Join(t.TempDir(), "b"), Options{}); err == nil {
		t.Fatal("an output may not use the bundle's own names")
	}
}

func TestPrivateDataAndInnerLinksNeedNoConsent(t *testing.T) {
	dir := t.TempDir()
	b := storageBundle(t, t.TempDir(), dir)
	if log, err := ctlRun(t, b, installEnv(t), "install"); err != nil {
		t.Fatal(err, log)
	}
	data := filepath.Join(dir, "mnt", "data")
	private := filepath.Join(data, "private")
	if err := os.Mkdir(private, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(private, 0700)
	writeGoldenInput(t, filepath.Join(data, "real"), nil, 0600)
	if err := os.Symlink("real", filepath.Join(data, "inner")); err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{"install", "start", "stop", "restart"} {
		if log, err := ctlRun(t, b, installEnv(t), verb); err != nil {
			t.Fatal(verb, err, log)
		}
	}
	outer := filepath.Join(data, "outer")
	if err := os.Symlink(t.TempDir(), outer); err != nil {
		t.Fatal(err)
	}
	if log, err := ctlRun(t, b, installEnv(t), "install"); err == nil || !strings.Contains(log, outer) || strings.Contains(log, "inner") {
		t.Fatal(err, log)
	}
}

func TestExternalMountMayBeReachedThroughALink(t *testing.T) {
	root := t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "run")); err != nil {
		t.Fatal(err)
	}
	src, b := t.TempDir(), filepath.Join(t.TempDir(), "b")
	man := placedManifest(filepath.Join(root, "app"), []string{"mnt/a"}) + "    - {source: " + root + "/run/socket, target: /run/socket}\n"
	writeGoldenInput(t, filepath.Join(src, "fa"), nil, 0600)
	writeGoldenInput(t, filepath.Join(src, bundle.ManifestFile), []byte(man), 0600)
	if err := Build(src, b, Options{}); err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{"install", "logs"} {
		args := []string{verb}
		if verb == "install" {
			args = append(args, "--accept-external-storage")
		}
		if log, err := ctlRun(t, b, installEnv(t), args...); err != nil {
			t.Fatal(verb, err, log)
		}
	}
}

func TestHostDirectoryMovesAndKeepsEditedConfiguration(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defs, dir, b := t.TempDir(), filepath.Join(home, "app"), filepath.Join(home, "bundle")
	writeGoldenInput(t, filepath.Join(defs, "example-client.yaml"), []byte("binary: {name: app, path: /bin/echo}\ncommand: [/bin/echo]\n"), 0600)
	src := writeExport(t)
	manifest := filepath.Join(src, bundle.ManifestFile)
	writeGoldenInput(t, manifest, []byte(readString(t, manifest)+"dir: "+dir+"\n"), 0600)
	if err := Build(defined(t, src, defs), b, Options{Platform: "darwin/arm64"}); err != nil {
		t.Fatal(err)
	}
	env := []string{"HOME=" + home}
	if err := os.Mkdir(filepath.Join(home, ".fake-launchd"), 0700); err != nil {
		t.Fatal(err)
	}
	install := func(from string, wantOK bool) string {
		t.Helper()
		log, err := ctlRun(t, from, env, "install", "--yes")
		if (err == nil) != wantOK {
			t.Fatal(err, log)
		}
		return log
	}
	install(b, true)
	config := filepath.Join(dir, "mnt/config.json")
	writeGoldenInput(t, config, []byte("edited"), 0600)
	if err := os.MkdirAll(filepath.Join(dir, "mnt/var"), 0700); err != nil {
		t.Fatal(err)
	}
	install(b, true)
	kept, err := filepath.Glob(filepath.Join(dir, ".rhumb-backup/*/mnt/config.json"))
	if err != nil || len(kept) != 1 || readString(t, kept[0]) != "edited" || readString(t, config) == "edited" {
		t.Fatal("edited configuration was not kept", kept, err)
	}
	moved := filepath.Join(home, "moved")
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	if log := install(moved, false); !strings.Contains(log, "Move it back") || exists(dir) {
		t.Fatal(log)
	}
}
