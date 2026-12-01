package resolve

import (
	"testing"

	"github.com/d0u9/rhumb/inventory"
)

func TestRouteOriginIsOnlyAllowedFirst(t *testing.T) {
	const origin = "host-a/example-client"
	inv := &inventory.Root{Routes: map[string]inventory.Route{
		"origin": {Hops: []string{origin, "host-b/example-server:web"}},
		"late":   {Hops: []string{"host-b/example-server:web", origin}},
	}}
	g := Resolve(inv)
	if id, ok := g.Origin("origin"); !ok || id != origin || g.RouteError("origin") != nil {
		t.Fatalf("origin = %q, present = %v, route error = %v", id, ok, g.RouteError("origin"))
	}
	if _, ok := g.Origin("late"); ok || g.RouteError("late") == nil {
		t.Fatal("portless hop accepted after the first position")
	}
	if _, err := ParseHop(origin); err == nil {
		t.Fatal("portless hop accepted outside a route")
	}
}
