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
		NetworkOf: platform.NodeNetwork, Ports: inventory.PortsOf(map[string]int{"metrics": 9100})}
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

// Rule 14, for programs on one node's network that write no bind: they share
// it whatever runs them, and are told of it once.
func TestBindConflicts_OnTheNodesNetwork(t *testing.T) {
	ports := inventory.PortsOf(map[string]int{"main": 9100})
	container := inventory.Instance{ID: "host-a/a", Name: "a", Service: "s", Runtime: platform.Docker, NetworkOf: platform.NodeNetwork, Ports: ports}
	process := inventory.Instance{ID: "host-a/b", Name: "b", Service: "s", Ports: ports}
	second := container
	second.ID, second.Name = "host-a/b", "b"
	bound := process
	bound.Bind = "192.0.2.1"
	published := inventory.Instance{ID: "host-a/b", Name: "b", Service: "s", Runtime: platform.Docker, Containers: map[string]string{"apps": ""}, Ports: ports}
	for _, tc := range []struct {
		name   string
		other  inventory.Instance
		issues int
	}{
		{"a host process", process, 1},
		{"another container", second, 1},
		{"a port published there", published, 1},
		{"a host process bound elsewhere", bound, 0},
	} {
		c := installedContext(t, inventory.Node{ID: "host-a", Networks: inventory.Networks{"lan": "10.0.0.2"},
			Containers: []inventory.ContainerNetwork{{Name: "apps", Subnet: "172.29.0.0/24"}},
			Instances:  []inventory.Instance{container, tc.other}}, nil, "lan")
		ruleBindConflicts(c)
		if got := messages(c.issues); len(got) != tc.issues {
			t.Errorf("%s: got %q, want %d", tc.name, got, tc.issues)
		}
	}
}
