package engine

import (
	"encoding/json"
	"testing"

	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/internal/golden"
)

func TestPublishedEntrances(t *testing.T) {
	roots := golden.Roots(t)
	roots["caller-identity"] = "../derive/testdata/caller-identity"
	expected := map[string][]byte{}
	for name, root := range roots {
		root = golden.FakeRoot(t, root)
		l, err := Load(root)
		if err != nil {
			continue // a root that does not load has no entrances; its own test reports the error.
		}
		expected[name+".golden"] = entranceSnapshot(t, Renderer{Data: l})
	}
	golden.CheckDir(t, "testdata/entrances", expected, *updateRender)
}

func entranceSnapshot(t *testing.T, r Renderer) []byte {
	t.Helper()
	type downstream struct{ Route, Instance, Port, Published string }
	type exit struct {
		Instance, Port, Published string
		Number                    int
	}
	snapshot := struct {
		Names             map[string][]derive.Name
		Problems          []string
		ContainerNames    map[string]map[string][]derive.Name
		ContainerProblems map[string][]string
		Published         map[string]map[string]string
		Downstreams       map[string][]downstream
		Exits             map[string]*exit
	}{
		ContainerNames:    map[string]map[string][]derive.Name{},
		ContainerProblems: map[string][]string{},
		Published:         map[string]map[string]string{},
		Downstreams:       map[string][]downstream{},
		Exits:             map[string]*exit{},
	}
	snapshot.Names, snapshot.Problems = r.Data.Derived.Names()
	for _, node := range r.Data.Inv.Nodes {
		snapshot.ContainerNames[node.ID], snapshot.ContainerProblems[node.ID] = r.Data.Derived.ContainerNames(node.ID)
		for program := range node.Programs() {
			snapshot.Published[program.ID] = r.publishedFor(program.ID)
			for _, d := range r.downstreamsFor(program.ID, r.Data.Derived.FansOut(program.ID)) {
				snapshot.Downstreams[program.ID] = append(snapshot.Downstreams[program.ID], downstream{d.Route, d.Instance, d.Port, d.Published})
			}
		}
	}
	for edge := range r.Data.Derived.Edges() {
		up, err := r.upstreamVia(edge.Source(), &edge, nil)
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(up)
		if err != nil {
			t.Fatal(err)
		}
		var projection struct{ Exit *exit }
		if err := json.Unmarshal(data, &projection); err != nil {
			t.Fatal(err)
		}
		snapshot.Exits[edge.Route+":"+edge.Source()] = projection.Exit
	}
	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return append(data, '\n')
}
