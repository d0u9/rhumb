package derive

import (
	"testing"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

// A route entering at a forwarder writes its files in the exports of the
// service the credential ends at, so that is the service a person's and a
// device's export is checked against.
func TestExportServicesFollowTheCredential(t *testing.T) {
	inv := (&inventory.Root{
		Nodes: []inventory.Node{
			{ID: "host-a", Instances: []inventory.Instance{
				{Program: inventory.Program{ID: "host-a/relay", Name: "relay", Service: "example-relay", Ports: inventory.PortsOf(map[string]int{"in": 1})}},
				{Program: inventory.Program{ID: "host-a/server", Name: "server", Service: "example-server", Ports: inventory.PortsOf(map[string]int{"users": 2})}},
			}},
			{ID: "phone", Owner: "alice"},
		},
		Users:  map[string]inventory.User{"alice": {Access: []string{"r1"}}},
		Routes: map[string]inventory.Route{"r1": {Hops: []string{"host-a/relay:in", "host-a/server:users"}}},
	}).Normalized()
	g := resolve.Resolve(inv)
	m := Empty(g, map[string]confgen.Manifest{"example-relay": {Forwards: true}, "example-server": {}})
	got := m.ExportServices()
	for _, who := range []string{"alice", "phone"} {
		if !got[who]["example-server"] || got[who]["example-relay"] {
			t.Errorf("%s reaches %v, want example-server only", who, got[who])
		}
	}
}
