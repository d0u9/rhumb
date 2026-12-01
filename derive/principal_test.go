package derive

import (
	"testing"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/inventory"
)

func principalInventory() *inventory.Root {
	return &inventory.Root{
		Nodes: []inventory.Node{
			{ID: "home", Instances: []inventory.Instance{
				{ID: "home/local", Service: "local", Ports: inventory.PortsOf(map[string]int{"socks": 1080})},
				{ID: "home/proxy", Service: "proxy", Ports: inventory.PortsOf(map[string]int{"http": 80})},
			}},
			{ID: "far", Instances: []inventory.Instance{
				{ID: "far/server", Service: "server", Ports: inventory.PortsOf(map[string]int{"users": 443})},
			}},
		},
		Routes: map[string]inventory.Route{
			"out": {Hops: []string{"home/local:socks", "far/server:users"}},
			"web": {Hops: []string{"home/proxy:http", "far/server:users"}},
		},
		Users: map[string]inventory.User{
			"repeater": {Access: []string{"out"}},
			"dana":     {Access: []string{"web"}},
		},
	}
}

var principalManifests = map[string]confgen.Manifest{
	"local": {Upstream: confgen.UpstreamDecls{confgen.UpstreamShared: {}}},
	"proxy": {},
}

// TestDerivePrincipals_OneUserIsDerived: the only user granted the route an
// upstream-dialling instance enters becomes its principal; a service with no
// upstream gets none even though one user holds its route. The inventory is
// not written.
func TestDerivePrincipals_OneUserIsDerived(t *testing.T) {
	inv := principalInventory()
	got := derivePrincipals(testGraph(inv), principalManifests)
	if got["home/local"] != "repeater" || inv.Nodes[0].Instances[0].Principal != "" {
		t.Fatalf("principals = %v, inventory %q; want repeater derived, none written", got, inv.Nodes[0].Instances[0].Principal)
	}
	if p, ok := got["home/proxy"]; ok {
		t.Fatalf("proxy principal = %q, want none", p)
	}
}

// TestDerivePrincipals_SeveralUsersDeriveNothing: two users on the route leave
// the instance dialling as itself.
func TestDerivePrincipals_SeveralUsersDeriveNothing(t *testing.T) {
	inv := principalInventory()
	inv.Users["dana"] = inventory.User{Access: []string{"out", "web"}}
	if p, ok := derivePrincipals(testGraph(inv), principalManifests)["home/local"]; ok {
		t.Fatalf("principal = %q, want none", p)
	}
}

// TestDerivePrincipals_KeepsAWrittenPrincipal: a written principal wins.
func TestDerivePrincipals_KeepsAWrittenPrincipal(t *testing.T) {
	inv := principalInventory()
	inv.Nodes[0].Instances[0].Principal = "dana"
	if p := derivePrincipals(testGraph(inv), principalManifests)["home/local"]; p != "dana" {
		t.Fatalf("principal = %q, want dana written", p)
	}
}
