package deploy

import (
	"debug/elf"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/internal/hostprogram"
)

func TestPrivateToolRuntime(t *testing.T) {
	src, defs, dst := writeExport(t), t.TempDir(), filepath.Join(t.TempDir(), "bundle")
	primary := filepath.Join(t.TempDir(), "main")
	writeGoldenInput(t, primary, []byte("#!/bin/sh\nexec helper\n"), 0755)
	sys := t.TempDir()
	writeGoldenInput(t, filepath.Join(sys, "helper"), []byte("#!/bin/sh\necho system\n"), 0755)
	before := os.Getenv("PATH")
	opt := Options{Platform: "darwin/arm64", Binary: primary}
	for _, version := range []string{"1.0", "2.0"} {
		definition := `binary: {name: main, path: /opt/example/main}
command: ['{bin}/main']
tools:
  - name: helper
    release:
      github: example-org/example-tool
      version: "` + version + `"
      url: helper-{target}
      targets: {darwin/arm64: mac}
`
		writeGoldenInput(t, filepath.Join(defs, "example-client.yaml"), []byte(definition), 0600)
		fixture := releaseFixture{archive: []byte("#!/bin/sh\necho " + version + "\n")}
		if _, err := buildAll([]BuildTarget{{defined(t, src, defs), dst}}, opt, fixture.resolver()); err != nil {
			t.Fatal(err)
		}
		out, err := ctlRun(t, dst, []string{"PATH=" + sys + ":" + before}, "run")
		if err != nil || strings.TrimSpace(out) != version {
			t.Fatalf("version %s: %s %v", version, out, err)
		}
		if os.Getenv("PATH") != before || !strings.Contains(readString(t, filepath.Join(sys, "helper")), "system") {
			t.Fatal("changed host environment")
		}
	}
}

func TestPrivateToolRefusals(t *testing.T) {
	svc := hostprogram.Service{Program: hostprogram.Program{Binary: hostprogram.Binary{Name: "main"}}}
	r := &hostprogram.Release{Version: "1", URL: "https://example.test/{version}/tool", Targets: map[string]string{"linux/amd64": "linux"}}
	for _, b := range []hostprogram.Binary{
		{Name: "main", Sources: hostprogram.Sources{Release: r}},
		{Name: "../tool", Sources: hostprogram.Sources{Release: r}},
		{Name: "tool", Sources: hostprogram.Sources{Package: "example"}},
		{Name: "tool", Sources: hostprogram.Sources{Path: "/usr/bin/example"}},
		{Name: "tool", Sources: hostprogram.Sources{Go: &hostprogram.GoSource{Package: "example.test/helper", Version: "latest"}}},
		{Name: "tool", Sources: hostprogram.Sources{Release: &hostprogram.Release{Version: "latest"}}},
	} {
		svc.Tools = []hostprogram.Binary{b}
		if _, err := planTools(svc, "linux/amd64", Options{}); err == nil {
			t.Errorf("accepted %+v", b)
		}
	}
	svc.Tools = []hostprogram.Binary{{Name: "helper", Sources: hostprogram.Sources{Release: r}}, {Name: "Helper", Sources: hostprogram.Sources{Release: r}}}
	if _, err := planTools(svc, "linux/amd64", Options{}); err == nil {
		t.Fatal("accepted colliding tool names")
	}
}

func TestPrivateGoToolUsesTargetPlatform(t *testing.T) {
	tool, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOPROXY", "file://"+goTestProxy(t))
	t.Setenv("GOSUMDB", "off")
	cache := t.TempDir()
	t.Setenv("GOMODCACHE", cache)
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(cache, "example.test", "tool@v1.0.0"), 0700) })
	src, defs, dst := writeExport(t), t.TempDir(), t.TempDir()
	writeGoldenInput(t, filepath.Join(defs, "example-client.yaml"), []byte(`binary: {name: main, path: /opt/example/main}
command: ['{bin}/main']
tools:
  - name: example-index
    go: {package: example.test/tool, version: v1.0.0}
`), 0600)
	if err := Build(installedIn(t, defined(t, src, defs), "/srv/rhumb"), dst, Options{Platform: "linux/amd64", GoToolchain: tool}); err != nil {
		t.Fatal(err)
	}
	f, err := elf.Open(filepath.Join(dst, "mnt/bin/example-index"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if f.Machine != elf.EM_X86_64 {
		t.Fatal(f.Machine)
	}
}
