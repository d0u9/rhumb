package cli

import (
	"archive/zip"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/internal/testfixture"
	"github.com/d0u9/rhumb/target"
)

func TestExportFolder_WritesUnderEachNodeAndUnmanagedUserDirectory(t *testing.T) {
	root, secretsDir := testfixture.BuildExportableRoot(t)
	r, instances := exportAll(t, root, secretsDir)
	dest := t.TempDir()
	if err := ExportFolder(r, instances, dest, false); err != nil {
		t.Fatalf("ExportFolder: %v", err)
	}

	want := []string{
		filepath.Join(dest, "files", "srv", "hysteria2", "u-node-group-09", "config.yaml"),
		filepath.Join(dest, "files", "friend-a", "hysteria2-link", "yak-default-sea-hysteria2-link", "share.txt"),
	}
	for _, p := range want {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("missing export file %s: %v", p, err)
		}
	}

	data, err := os.ReadFile(want[1])
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "hysteria2://203.0.113.10:443\n" {
		t.Fatalf("share.txt = %q", data)
	}
}

func TestExportFolder_RenderFailureWritesNothing(t *testing.T) {
	root, secretsDir := testfixture.BuildExportableRoot(t)
	// Break the server template so rendering u-node-group-09 fails, after yak-default-sea-hysteria2-link
	// would already have rendered if instances were processed in the other
	// order — exportAll sorts, so u-node-group-09 (the broken one) comes
	// first and yak-default-sea-hysteria2-link must still not be written.
	testfixture.WriteFile(t, filepath.Join(root, "services", "hysteria2", "templates", "server.yaml.tmpl"),
		"{{ required .nonexistent \"required field\" }}")
	r, instances := exportAll(t, root, secretsDir)
	dest := t.TempDir()
	if err := ExportFolder(r, instances, dest, false); err == nil {
		t.Fatal("ExportFolder: want an error, the template is broken")
	}

	entries, _ := os.ReadDir(dest)
	if len(entries) != 0 {
		t.Fatalf("dest = %v, want nothing written after a render failure", entries)
	}
}

func TestExportFolder_RefusesAnExistingFile(t *testing.T) {
	root, secretsDir := testfixture.BuildExportableRoot(t)
	r, instances := exportAll(t, root, secretsDir)

	dest := t.TempDir()
	if err := ExportFolder(r, instances, dest, false); err != nil {
		t.Fatalf("ExportFolder: %v", err)
	}
	if err := ExportFolder(r, instances, dest, false); err == nil {
		t.Fatal("ExportFolder: want an error exporting into a destination that already holds these files")
	}
}

func TestExportZip_WritesOneArchiveWithBothEntries(t *testing.T) {
	root, secretsDir := testfixture.BuildExportableRoot(t)
	r, instances := exportAll(t, root, secretsDir)

	zipPath := filepath.Join(t.TempDir(), "export.zip")
	if err := ExportZip(r, instances, zipPath, false); err != nil {
		t.Fatalf("ExportZip: %v", err)
	}

	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatalf("opening zip: %v", err)
	}
	defer zr.Close()

	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	for _, want := range []string{
		"files/srv/hysteria2/u-node-group-09/config.yaml",
		"files/friend-a/hysteria2-link/yak-default-sea-hysteria2-link/share.txt",
	} {
		if !names[want] {
			t.Fatalf("zip entries = %v, want %q among them", names, want)
		}
	}
}

func TestExportZip_RenderFailureWritesNothing(t *testing.T) {
	root, secretsDir := testfixture.BuildExportableRoot(t)
	testfixture.WriteFile(t, filepath.Join(root, "services", "hysteria2", "templates", "server.yaml.tmpl"),
		"{{ required .nonexistent \"required field\" }}")
	r, instances := exportAll(t, root, secretsDir)

	zipPath := filepath.Join(t.TempDir(), "export.zip")
	if err := ExportZip(r, instances, zipPath, false); err == nil {
		t.Fatal("ExportZip: want an error, the template is broken")
	}
	if _, err := os.Stat(zipPath); err == nil {
		t.Fatal("a zip was written despite the render failure")
	}
}

// exportAll loads root and returns its renderer with every instance that is
// not broken, sorted — the export tests care about what gets exported, not
// about how the instances were chosen.
func exportAll(t *testing.T, root, secretsDir string) (engine.Renderer, []string) {
	t.Helper()
	l, err := engine.Load(root)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	var instances []string
	for _, n := range buildTree(target.List(l.Resolved, l.Derived)) {
		for _, inst := range n.instances {
			if inst.broken == "" {
				instances = append(instances, inst.name)
			}
		}
	}
	slices.Sort(instances)
	return engine.Renderer{Data: l, RootPath: root, Secrets: engine.SecretsAt(secretsDir)}, instances
}

func TestIndentJSON(t *testing.T) {
	got := string(engine.IndentJSON([]byte(`{"b":1,"a":[1,2]}`)))
	want := "{\n  \"b\": 1,\n  \"a\": [\n    1,\n    2\n  ]\n}\n"
	if got != want {
		t.Fatalf("indentJSON = %q, want %q", got, want)
	}
	if got := string(engine.IndentJSON([]byte("not json"))); got != "not json" {
		t.Fatalf("indentJSON(invalid) = %q, want it unchanged", got)
	}
}

func TestZipPreservesExistingDestination(t *testing.T) {
	root, secrets := testfixture.BuildExportableRoot(t)
	r, instances := exportAll(t, root, secrets)
	dest := filepath.Join(t.TempDir(), "existing.zip")
	if err := os.WriteFile(dest, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if ExportZip(r, instances, dest, false) == nil {
		t.Fatal("overwrote archive")
	}
	if data, err := os.ReadFile(dest); err != nil || string(data) != "original" {
		t.Fatal(err)
	}
}
