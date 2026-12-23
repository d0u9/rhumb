package engine

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// layoutRoot holds a node with one bundle and one artifact, and a node with
// two of each.
func layoutRoot(t *testing.T) Loaded {
	t.Helper()
	root := t.TempDir()
	for name, body := range map[string]string{
		"services/app/confgen.yaml":       "auth: none\ndefaults: document\ntemplate: templates/app.tmpl\noutput: app.conf\n",
		"services/app/defaults.yaml":      "{}\n",
		"services/app/templates/app.tmpl": "example\n",
		"nodes/node-1.yaml":               "id: node-1\nhost: host-a\ninstances: [{id: a, service: app}]\nartifacts: {tools: {}}\n",
		"nodes/node-2.yaml":               "id: node-2\nhost: host-b\ninstances: [{id: a, service: app}, {id: b, service: app}]\nartifacts: {tools: {}, other: {}}\n",
		"networks.yaml":                   "networks: [{name: internet}]\nuniversal: internet\n",
		"hosts.yaml":                      "hosts: {host-a: {endpoints: {internet: {address: 203.0.113.10}}}, host-b: {endpoints: {internet: {address: 203.0.113.11}}}}\n",
	} {
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	l, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestExportKindDestinations(t *testing.T) {
	l := layoutRoot(t)
	for _, tc := range []struct {
		kind          ExportKind
		sources, want []string
	}{
		{BundleExport, nil, nil},
		{BundleExport, []string{"node-1/app/a"}, []string{"bundles"}},
		{BundleExport, []string{"node-2/app/a", "node-2/app/b"}, []string{"bundles/app/a", "bundles/app/b"}},
		// One of several keeps its name, or it would land among the others.
		{BundleExport, []string{"node-2/app/a"}, []string{"bundles/app/a"}},
		{BundleExport, []string{"node-1/app/a", "node-2/app/a"}, []string{"bundles/node-1", "bundles/node-2/app/a"}},
		{ArtifactExport, []string{"node-1/tools"}, []string{"artifacts"}},
		{ArtifactExport, []string{"node-2/tools"}, []string{"artifacts/tools"}},
		{FileExport, []string{"node-1/app/a/app.conf"}, []string{"files/app/a/app.conf"}},
		{FileExport, []string{"alice/app-link/a/share.txt"}, []string{"files/app-link/a/share.txt"}},
	} {
		if got := tc.kind.Destinations(l, tc.sources); !slices.Equal(got, tc.want) {
			t.Errorf("%s: Destinations(%v) = %q, want %q", tc.kind.dir, tc.sources, got, tc.want)
		}
	}
}

func TestExportKindPlaceKeepsTheFilesGiven(t *testing.T) {
	files := []File{{Path: "node-1/app/a/run.sh", Bytes: []byte("x"), Executable: true}}
	placed := FileExport.Place(Loaded{}, files)
	if placed[0].Path != "files/app/a/run.sh" || string(placed[0].Bytes) != "x" || !placed[0].Executable {
		t.Errorf("placed = %+v", placed[0])
	}
	if files[0].Path != "node-1/app/a/run.sh" {
		t.Errorf("Place changed its input: %q", files[0].Path)
	}
}
