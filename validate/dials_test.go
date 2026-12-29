package validate

import (
	"slices"
	"testing"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/inventory"
)

// A dial stays on its node, whether or not the two nodes share a network; a
// route that starts at the instance leaves it.
func TestDialStaysOnItsNode(t *testing.T) {
	for _, tc := range []struct {
		name, dial string
		route      []string
		want       []string
	}{
		{name: "same node", dial: "host-a/server:web"},
		{name: "another node", dial: "host-b/server:web",
			want: []string{`instance "host-a/client" dials "backend" at instance "host-b/server", on another node: start a route at "host-a/client" instead`}},
		{name: "a route to another node", route: []string{"host-a/client", "host-b/server:web"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := func(id string) inventory.Instance {
				return inventory.Instance{ID: id, Name: "server", Service: "server", Ports: inventory.PortsOf(map[string]int{"web": 80})}
			}
			client := inventory.Instance{ID: "host-a/client", Name: "client", Service: "client"}
			if tc.dial != "" {
				client.Dials = map[string]string{"backend": tc.dial}
			}
			inv := &inventory.Root{
				Networks: []string{"lan"},
				Nodes: []inventory.Node{
					{ID: "host-a", Networks: inventory.Networks{"lan": "192.0.2.1"}, Instances: []inventory.Instance{client, server("host-a/server")}},
					{ID: "host-b", Networks: inventory.Networks{"lan": "192.0.2.2"}, Instances: []inventory.Instance{server("host-b/server")}},
				},
			}
			if tc.route != nil {
				inv.Routes = map[string]inventory.Route{"backend": {Hops: tc.route}}
			}
			manifests := map[string]confgen.Manifest{"client": {Template: "t"}, "server": {Template: "t"}}
			got := messages(validateInventory(inv, manifests, nil, derived(t, inv, manifests), nil))
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
