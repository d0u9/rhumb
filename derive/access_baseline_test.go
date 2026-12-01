package derive

import (
	"testing"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/inventory"
)

func TestAccessDeduplication(t *testing.T) {
	model := accessFixture(t)
	counts := map[string]int{}
	for access := range model.Accesses() {
		if access.Instance == "host-a/example-server" && access.Port == "web" {
			counts[access.Principal.ID]++
		}
	}
	for _, id := range []string{"alice/default", "host-a/example-client"} {
		if counts[id] != 1 {
			t.Errorf("%s: got %d records, want one", id, counts[id])
		}
	}
}

func accessFixture(t *testing.T) *Model {
	t.Helper()
	inv := &inventory.Root{
		Nodes: []inventory.Node{{ID: "host-a", Networks: inventory.Networks{"example-net": "192.0.2.10"}, Instances: []inventory.Instance{
			{ID: "host-a/example-client", Service: "example-client", Ports: inventory.PortsOf(map[string]int{"web": 8080}), Dials: map[string]string{"example-dial": "host-a/example-server:web"}},
			{ID: "host-a/example-server", Service: "example-server", Ports: inventory.PortsOf(map[string]int{"web": 8081})},
		}}},
		Users: map[string]inventory.User{"alice": {Access: []string{"example-first", "example-second"}}},
		Routes: map[string]inventory.Route{
			"example-first":  {Hops: []string{"host-a/example-server:web"}},
			"example-second": {Hops: []string{"host-a/example-server:web"}},
			"example-chain":  {Hops: []string{"host-a/example-client:web", "host-a/example-server:web"}},
		},
	}
	model, err := deriveInventory(inv, map[string]confgen.Manifest{"example-server": {Auth: confgen.AuthPerPrincipal}})
	if err != nil {
		t.Fatal(err)
	}
	return model
}
