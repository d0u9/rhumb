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

func TestProcedureMovesWholeManagedDirectory(t *testing.T) {
	r := migrationReport{OldID: "node-a", NewID: "node-b"}
	r.Procedure = migrationProcedure{
		Scenario: Replace,
		Old:      []migrationRuntime{{Service: "example", Instance: "sample", Dir: "/srv/docker/sample", Stop: "down"}},
		New:      []migrationRuntime{{Service: "example", Instance: "sample", Dir: "/srv/new/sample", Stop: "down", Export: "files/example/sample"}},
		Pair:     map[string]string{"sample": "sample"},
	}
	var b bytes.Buffer
	r.writeProcedure(&b, nil)
	last := -1
	for _, want := range []string{
		"(cd '/srv/docker/sample' && sudo ./ctl down)",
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
