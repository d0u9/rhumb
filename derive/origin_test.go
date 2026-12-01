package derive_test

import (
	"slices"
	"testing"

	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/internal/golden"
	"github.com/d0u9/rhumb/resolve"
)

func TestRouteOriginModel(t *testing.T) {
	const root = "testdata/route-origin"
	l, err := engine.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	const origin = "host-a/monitor-01"
	edge, ok := l.Derived.EdgeOn("push-monitor", origin)
	if !ok || edge.Address == "127.0.0.1" || edge.Network == "" ||
		edge.TerminalHop() != (resolve.Hop{Instance: "host-b/gate-01", Port: "web"}) {
		t.Fatalf("origin edge = %+v, present %v", edge, ok)
	}
	want := derive.Source{Kind: derive.SourceRouteOrigin, Name: "push-monitor", From: origin}
	if a, ok := l.Derived.UpstreamAccess(edge); !ok || a.Principal.ID != origin || !slices.Contains(a.Sources, want) {
		t.Fatalf("origin access = %+v, present %v", a, ok)
	}
	golden.CheckDir(t, "testdata/route-origin-model",
		map[string][]byte{"model.golden": []byte(dumpModel(t, root, l))}, *update)
}

func TestRouteOriginUsesExplicitPrincipal(t *testing.T) {
	l, err := engine.Load("testdata/route-origin")
	if err != nil {
		t.Fatal(err)
	}
	inv := l.Inv.Clone()
	const origin = "host-a/monitor-01"
	for i := range inv.Nodes {
		if inv.Nodes[i].ID == "host-a" {
			inv.Nodes[i].Instances[0].Principal = "alice"
		}
	}
	m, err := derive.Derive(resolve.Resolve(inv), l.Manifests)
	if err != nil {
		t.Fatal(err)
	}
	edge, _ := m.EdgeOn("push-monitor", origin)
	if a, ok := m.UpstreamAccess(edge); !ok || a.Principal.ID != "alice/default" {
		t.Fatalf("origin access = %+v, present %v", a, ok)
	}
}
