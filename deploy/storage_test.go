package deploy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
)

func TestStorageWarningsSeparateDependenciesFromData(t *testing.T) {
	m := bundle.Manifest{Container: &bundle.Container{
		Dir: "/srv/app", Volumes: map[string]string{"records": "/records"},
		Mounts: []bundle.Mount{
			{Source: "/srv/app/mnt/etc", Target: "/etc/app"},
			{Source: "/srv/app/mnt-other", Target: "/data"},
			{Source: "/shared/rules", Target: "/rules", ReadOnly: true},
		},
	}, Files: []bundle.File{{Place: "/shared/file"}}}
	got := strings.Join(StorageWarnings(m), "\n")
	for _, want := range []string{"Named volume: records", "Writable external mount: /srv/app/mnt-other", "Read-only external dependency: /shared/rules", "External file: /shared/file"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if strings.Contains(got, "/mnt/etc") {
		t.Fatal(got)
	}
}

func TestRebuildPreservesUntrackedFilesAndRejectsUnsafeOwnership(t *testing.T) {
	src, dst := writeExport(t), t.TempDir()
	opt := Options{Services: testDefs, Platform: "darwin/arm64"}
	build := func() ([]BuildResult, error) { return BuildAll([]BuildTarget{{Source: src, Destination: dst}}, opt) }
	if _, err := build(); err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(dst, "mnt", "var", "local")
	if err := os.MkdirAll(filepath.Dir(local), 0700); err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, local, []byte("keep"), 0600)
	link := filepath.Join(dst, "mnt", "link")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	result, err := build()
	if err != nil || len(result[0].Warnings) != 1 {
		t.Fatalf("link not reported: %v %v", result, err)
	}
	file := filepath.Join(dst, HostManagedFile)
	old := readString(t, file)
	for _, name := range []string{"mnt/var/local", "../outside", "mnt/link/file"} {
		writeGoldenInput(t, file, []byte(old+name+"\n"), 0600)
		if _, err := build(); err == nil {
			t.Errorf("accepted %s", name)
		}
		if readString(t, local) != "keep" {
			t.Fatal("lost untracked data")
		}
	}
}

func TestVolumeLifecycle(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "app")
	b := storageBundle(t, root, dir, false)
	bin := t.TempDir()
	writeGoldenInput(t, filepath.Join(bin, "docker"), []byte(`#!/bin/sh
case "$1 $2" in
"image inspect") [ "$IMAGE" != unknown ] || exit 1; printf '%s\n' "$IMAGE" ;;
"container ls") echo srv.app ;;
"container inspect") printf '%s\n' "$LIVE" ;;
*) exit 1 ;;
esac
`), 0755)
	env := []string{"COMPOSE=" + fakeCompose(t, root), "PATH=" + bin + ":" + os.Getenv("PATH")}
	for _, tc := range []struct{ verb, image, live, want string }{
		{"install", "/data\n/cache", "", "/cache"},
		{"install", "unknown", "", "Cannot verify"},
		{"install", "/data/child", "", "/data/child"},
		{"up", "/cache", "", "/cache"},
		{"down", "", "volume /volumes/random /records", "/records"},
		{"uninstall", "", "volume /volumes/random /records", "/records"},
	} {
		log, e := ctlRun(t, b, append(env, "IMAGE="+tc.image, "LIVE="+tc.live), tc.verb)
		if e == nil || !strings.Contains(log, tc.want) || !strings.Contains(log, "--accept-external-storage") || exists(dir) || exists(filepath.Join(root, "calls")) {
			t.Fatalf("%s changed state or missed warning: %v %s", tc.verb, e, log)
		}
	}
	if log, e := ctlRun(t, b, append(env, "IMAGE=/data"), "install"); e != nil {
		t.Fatal(e, log)
	}
	for _, verb := range []string{"down", "uninstall"} {
		if log, e := ctlRun(t, b, append(env, "LIVE=volume /volumes/random /records"), verb, "--accept-external-storage"); e != nil || !strings.Contains(log, "/records") {
			t.Fatal(e, log)
		}
	}
	if got := readString(t, filepath.Join(root, "calls")); got != "up -d\ndown\ndown\n" {
		t.Fatal(got)
	}
}

func TestPullAlwaysNeedsStorageReview(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "app")
	b := storageBundle(t, root, dir, true)
	env := []string{"COMPOSE=" + fakeCompose(t, root), "PATH=" + fakeDocker(t) + ":" + os.Getenv("PATH")}
	log, e := ctlRun(t, b, env, "install")
	if e == nil || !strings.Contains(log, "next pull") || exists(dir) {
		t.Fatal(e, log)
	}
}

func storageBundle(t *testing.T, root, dir string, always bool) string {
	t.Helper()
	src, b := t.TempDir(), filepath.Join(root, "bundle")
	man := strings.Replace(placedManifest(dir, []string{"mnt/etc/app"}), dir+"/data", dir+"/mnt/data", 1)
	if always {
		man = strings.Replace(man, "  image:", "  pull: always\n  image:", 1)
	}
	writeGoldenInput(t, filepath.Join(src, "fa"), []byte("test"), 0600)
	writeGoldenInput(t, filepath.Join(src, bundle.ManifestFile), []byte(man), 0600)
	if err := Build(src, b, Options{}); err != nil {
		t.Fatal(err)
	}
	return b
}
