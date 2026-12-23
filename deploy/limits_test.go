package deploy

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
)

// limitedExport is a host export whose manifest carries limits.
func limitedExport(t *testing.T, c goldenCase, limits string) string {
	t.Helper()
	src := goldenSrc(t, c)
	addLimits(t, src, limits)
	return src
}

func addLimits(t *testing.T, src, limits string) {
	t.Helper()
	file := filepath.Join(src, bundle.ManifestFile)
	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString("\nlimits: " + limits + "\n"); err != nil {
		t.Fatal(err)
	}
}

// Build and Describe refuse the same limits with the same words.
func assertLimitsRefused(t *testing.T, src string, opt Options, want string) {
	t.Helper()
	m, err := bundle.Read(src)
	if err != nil {
		t.Fatal(err)
	}
	buildErr := Build(src, filepath.Join(t.TempDir(), "bundle"), opt)
	if describeErr := Describe(m, opt).Err; buildErr == nil || !strings.Contains(buildErr.Error(), want) || fmt.Sprint(buildErr) != fmt.Sprint(describeErr) {
		t.Fatalf("Build=%v; Describe=%v; want %q", buildErr, describeErr, want)
	}
}

func TestLaunchdLimits(t *testing.T) {
	c := goldenCase{service: "example-path", platform: "darwin/arm64"}
	opt := goldenOptions(goldenDefs(t), c)
	assertLimitsRefused(t, limitedExport(t, c, "{memory: 1g, swap: 0, cpus: unlimited}"), opt, "limits memory, swap: launchd cannot limit a program")
	if err := Build(limitedExport(t, c, "{memory: unlimited, pids: unlimited}"), filepath.Join(t.TempDir(), "bundle"), opt); err != nil {
		t.Fatalf("unlimited needs nothing enforced: %v", err)
	}
}
