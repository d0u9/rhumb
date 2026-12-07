package derive_test

import (
	"slices"
	"testing"

	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/internal/golden"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

func TestCallerIdentityAccess(t *testing.T) {
	const root = "testdata/caller-identity"
	l, err := engine.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	accesses := slices.Collect(l.Derived.Accesses())
	for _, a := range accesses {
		if a.Instance == "host-b/proxy-01" || a.Principal.ID == "host-b/proxy-01" {
			t.Errorf("proxy has route access: %+v", a)
		}
	}
	if !slices.ContainsFunc(accesses, func(a derive.Access) bool {
		return a.Instance == "host-b/gate-01" && a.Port == "web" && a.Principal.ID == "alice/default"
	}) {
		t.Fatalf("missing access for alice at gate: %+v", accesses)
	}
	golden.CheckDir(t, "testdata/caller-identity-model",
		map[string][]byte{"model.golden": []byte(dumpModel(t, root, l))}, *update)
}

func TestCallerIdentityRouteNeedsAnExit(t *testing.T) {
	l, err := engine.Load("testdata/caller-identity")
	if err != nil {
		t.Fatal(err)
	}
	inv := l.Inv.Clone()
	inv.Routes["push"] = inventory.Route{Hops: []string{"host-b/proxy-01:https"}}
	g := resolve.Resolve(inv)
	model, err := derive.Derive(g, l.Manifests)
	if err != nil {
		t.Fatal(err)
	}
	const want = `route "push" ends on "host-b/proxy-01", which passes its caller's identity: the route needs a hop that authenticates`
	if err := model.RouteIdentityError("push"); err == nil || err.Error() != want {
		t.Fatalf("error = %v, want %q", err, want)
	}
	if len(slices.Collect(model.Accesses())) != 0 {
		t.Fatal("route with no credential target produced access")
	}
}

// A route naming the proxy's own site ends there: nothing sits behind it to
// authenticate, and only a credential opening it needs one.
func TestCallerIdentityRouteToOwnSite(t *testing.T) {
	l, err := engine.Load("testdata/caller-identity")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, access string
		wantErr      bool
	}{
		{"home.example.com", "", false},
		{"home.example.com", "home", true},
		{"", "", true},
	} {
		inv := l.Inv.Clone()
		publishOwnSite(t, inv, "host-b/proxy-01", "https", "home.example.com")
		inv.Routes["home"] = inventory.Route{Hops: []string{"host-b/proxy-01:https"}, Name: tc.name}
		alice := inv.Users["alice"]
		if tc.access != "" {
			alice.Access = append(alice.Access, tc.access)
		}
		inv.Users["alice"] = alice
		model, err := derive.Derive(resolve.Resolve(inv), l.Manifests)
		if err != nil {
			t.Fatal(err)
		}
		if got := model.RouteIdentityError("home") != nil; got != tc.wantErr {
			t.Errorf("name %q access %q: error = %v, want error %t", tc.name, tc.access, model.RouteIdentityError("home"), tc.wantErr)
		}
	}
}

// publishOwnSite gives an instance's port one name it answers to itself.
func publishOwnSite(t *testing.T, inv *inventory.Root, id, port, name string) {
	t.Helper()
	for i := range inv.Nodes {
		for j := range inv.Nodes[i].Instances {
			if inst := &inv.Nodes[i].Instances[j]; inst.ID == id {
				p := inst.Ports[port]
				p.Published, p.Names = name, []string{name}
				inst.Ports[port] = p
				return
			}
		}
	}
	t.Fatalf("no instance %q", id)
}
