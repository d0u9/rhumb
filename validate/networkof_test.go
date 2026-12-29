package validate

import (
	"slices"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/internal/platform"
	"github.com/d0u9/rhumb/inventory"
)

// nodeNetworkContext is a meter on its node's network, which a container beside
// it dials at the gateway of apps.
func nodeNetworkContext(t *testing.T, edit func(meter *inventory.Instance)) *checkContext {
	t.Helper()
	meter := inventory.Instance{ID: "host-a/meter", Name: "meter", Service: "meter", Runtime: platform.Docker,
		NetworkOf: inventory.NetworkOfNode, Ports: inventory.PortsOf(map[string]int{"metrics": 9100})}
	edit(&meter)
	return installedContext(t, inventory.Node{ID: "host-a",
		Containers: []inventory.ContainerNetwork{{Name: "apps", Subnet: "172.29.0.0/24", Gateway: "172.29.0.1"}},
		Instances: []inventory.Instance{meter,
			{ID: "host-a/reader", Name: "reader", Service: "reader", Runtime: platform.Docker,
				Containers: map[string]string{"apps": ""}, Dials: map[string]string{"meter": "host-a/meter:metrics"}},
		}}, nil)
}

// Rule 32, for a program on its node's network.
func TestNetworkOf(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*inventory.Instance)
		want string // "" when nothing is wrong
	}{
		{"valid", func(*inventory.Instance) {}, ""},
		{"another value", func(i *inventory.Instance) { i.NetworkOf = "host" }, `network_of "host" is not node`},
		{"a host process", func(i *inventory.Instance) { i.Runtime = platform.Host }, "is on its node's network already"},
		{"a container network too", func(i *inventory.Instance) { i.Containers = map[string]string{"apps": ""} }, "it can join none"},
		{"a bind that covers it", func(i *inventory.Instance) { i.Bind = "172.29.0.1" }, ""},
		{"every interface", func(i *inventory.Instance) { i.Bind = "0.0.0.0" }, ""},
		{"a bind that leaves it out", func(i *inventory.Instance) { i.Bind = "127.0.0.1" }, `its port "metrics" is dialled at 172.29.0.1`},
	} {
		c := nodeNetworkContext(t, tc.edit)
		checkContainerMembership(c)
		got := messages(c.issues)
		if tc.want == "" && len(got) > 0 || tc.want != "" && !slices.ContainsFunc(got, func(m string) bool { return strings.Contains(m, tc.want) }) {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}
