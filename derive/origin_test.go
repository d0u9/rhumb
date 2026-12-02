package derive_test

import (
	"slices"
	"testing"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/internal/golden"
	"github.com/d0u9/rhumb/inventory"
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
		edge.Terminal != (resolve.Hop{Instance: "host-b/gate-01", Port: "web"}) {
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

func TestOriginUsesOwnAccountWithCallerIdentity(t *testing.T) {
	l, err := engine.Load("testdata/route-origin")
	if err != nil {
		t.Fatal(err)
	}
	const id = "host-a/monitor-01"
	inst, _, ok := l.Resolved.Instance(id, resolve.SkipBroken)
	if !ok {
		t.Fatal("missing origin")
	}
	manifest := l.Manifests[inst.Service]
	manifest.Identity = confgen.IdentityCaller
	l.Manifests[inst.Service] = manifest
	m, err := derive.Derive(l.Resolved, l.Manifests)
	if err != nil {
		t.Fatal(err)
	}
	edge, _ := m.EdgeOn("push-monitor", id)
	if a, ok := m.UpstreamAccess(edge); !ok || a.Principal.ID != id {
		t.Fatalf("origin access: %+v, %v", a, ok)
	}
}

func TestOriginCannotGrantUndeclaredDefaultCredential(t *testing.T) {
	l, err := engine.Load("testdata/route-origin")
	if err != nil {
		t.Fatal(err)
	}
	inv := l.Inv.Clone()
	const id = "host-a/monitor-01"
	for i := range inv.Nodes {
		if inv.Nodes[i].ID == "host-a" {
			inv.Nodes[i].Instances[0].Principal = "alice"
		}
	}
	user := inv.Users["alice"]
	user.Credentials = map[string]inventory.Credential{"phone": {}}
	inv.Users["alice"] = user
	m, err := derive.Derive(resolve.Resolve(inv), l.Manifests)
	if err != nil {
		t.Fatal(err)
	}
	edge, _ := m.EdgeOn("push-monitor", id)
	if a, ok := m.UpstreamAccess(edge); ok {
		t.Fatalf("unexpected origin access: %+v", a)
	}
}
