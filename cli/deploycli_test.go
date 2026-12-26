package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/deploy"
)

func TestReportBundleAssetsOmitsMigrationWarnings(t *testing.T) {
	var out bytes.Buffer
	ReportBundleAssets(&out, []deploy.BuildResult{{
		Destination: "bundle",
		Plan:        []string{"register service"},
		Assets:      []deploy.ResolvedAsset{{GitHub: "example/rules", Tag: "v1"}},
		Warnings:    []string{"Writable external mount: host path /shared/data"},
	}})
	got := out.String()
	if strings.Contains(got, "WARNING") || strings.Contains(got, "external mount") {
		t.Fatalf("migration warning in build report: %s", got)
	}
	for _, want := range []string{"register service", "example/rules@v1"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
}
