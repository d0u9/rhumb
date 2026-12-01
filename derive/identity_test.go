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
