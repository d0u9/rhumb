package migrate

import (
	"bytes"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/target"
)

func TestStorageReviewIncludesUnchangedVolumesAndUnknownStorage(t *testing.T) {
	r := migrationReport{OldID: "node-a", NewID: "node-b"}
	item := target.Target{Node: r.OldID, Service: "example", Instance: "sample"}
	m := bundle.Manifest{Schema: bundle.Schema, Node: item.Node, Service: item.Service, Instance: item.Instance, Container: &bundle.Container{Volumes: map[string]string{"records": "/data"}}}
	data, err := bundle.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	files := []engine.File{{Path: engine.ManifestPath(item.Node, item.Service, item.Instance), Bytes: data}}
	r.checkStorage("Before", item, files)
	item.Node = r.NewID
	r.checkStorage("After", item, nil)
	item.Node = "node-c"
	r.checkStorage("After", item, nil)
	if len(r.Storage) != 2 || !strings.Contains(r.Storage[0], "Named volume: records") || !strings.Contains(r.Storage[1], "Storage unknown") {
		t.Fatalf("storage review: %v", r.Storage)
	}
}

// What a definition declares external is listed for the machine move, and is
// not among the warnings.
func TestStorageReviewListsDeclaredExternalApart(t *testing.T) {
	r := migrationReport{OldID: "node-a", NewID: "node-b"}
	item := target.Target{Node: r.OldID, Service: "example", Instance: "sample"}
	review := func(m bundle.Manifest) string {
		t.Helper()
		m.Schema, m.Node, m.Service, m.Instance = bundle.Schema, item.Node, item.Service, item.Instance
		data, err := bundle.Encode(m)
		if err != nil {
			t.Fatal(err)
		}
		r.Storage, r.External = nil, nil
		r.checkStorage("Before", item, []engine.File{{Path: engine.ManifestPath(item.Node, item.Service, item.Instance), Bytes: data}})
		return string(r.markdown())
	}
	const note, warning = "> External by design.", "> **WARNING: Moving an instance's directory"
	generated := bundle.Manifest{
		Files: []bundle.File{{Path: "page", Place: "/srv/www/page", External: true}},
		Container: &bundle.Container{Dir: "/srv/sample", Mounts: []bundle.Mount{
			{Source: "/srv/sample/mnt/data", Target: "/data"},
			{Source: "/shared/media", Target: "/media", External: true},
			{Source: "/shared/rules", Target: "/rules", External: true, ReadOnly: true},
		}},
	}
	got := review(generated)
	for _, want := range []string{note,
		"Before `sample`: `External file: host path /srv/www/page`",
		"Before `sample`: `Writable external mount: host path /shared/media -> container path /media`",
		"Before `sample`: `Read-only external dependency: host path /shared/rules -> container path /rules`"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, warning) || strings.Contains(got, "mnt/data") {
		t.Errorf("declared storage is reported as a warning:\n%s", got)
	}
	own := &bundle.Container{Dir: "/srv/sample", Compose: "own.yaml", ComposeStorage: &bundle.ComposeStorage{External: []string{"/srv/news"}}}
	if got := review(bundle.Manifest{Container: own}); !strings.Contains(got, "`Mounted by the custom Compose file: host path /srv/news`") || strings.Contains(got, warning) {
		t.Errorf("compose_storage is not listed alone:\n%s", got)
	}
	generated.Files[0].External = false
	if got := review(generated); !strings.Contains(got, warning) || strings.Count(got, "/srv/www/page") != 1 {
		t.Errorf("an undeclared file is not a warning alone:\n%s", got)
	}
	if got := review(bundle.Manifest{Container: &bundle.Container{Dir: "/srv/sample"}}); strings.Contains(got, note) {
		t.Errorf("a note without declarations:\n%s", got)
	}
}

func TestProcedureMovesWholeManagedDirectory(t *testing.T) {
	r := migrationReport{OldID: "node-a", NewID: "node-b"}
	r.Procedure = migrationProcedure{
		Scenario: Replace,
		Old:      []migrationRuntime{{Service: "example", Instance: "sample", Dir: "/srv/docker/sample", Stop: "uninstall"}},
		New:      []migrationRuntime{{Service: "example", Instance: "sample", Dir: "/srv/new/sample", Stop: "uninstall", Export: "files/example/sample"}},
		Pair:     map[string]string{"sample": "sample"},
	}
	var b bytes.Buffer
	r.writeProcedure(&b, nil)
	last := -1
	for _, want := range []string{
		"(cd '/srv/docker/sample' && sudo ./ctl uninstall)",
		"sudo tar -C '/srv/docker/sample' -czpf \"$M/data/sample.tgz\" .",
		"sudo tar -C '/srv/new/sample' -xzpf \"$M/data/sample.tgz\"",
		"rhumb deploy build \"$M/new/files/example/sample\" --to \"$M/bundle/sample\"",
		"sudo \"$M/bundle/sample/ctl\" install",
	} {
		at := strings.Index(b.String(), want)
		if at <= last {
			t.Errorf("missing or out of order: %s", want)
		}
		last = at
	}
	if strings.Contains(b.String(), "its own service manager") || strings.Contains(b.String(), "No container mount to import") {
		t.Error("a managed instance is still left to the reader")
	}
}
