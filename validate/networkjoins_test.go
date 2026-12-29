package validate

import (
	"testing"

	"github.com/d0u9/rhumb/internal/platform"
	"github.com/d0u9/rhumb/inventory"
)

// joinedInventory adds hub, whose container is a member of home.
func joinedInventory() *inventory.Root {
	inv := validInventory()
	inv.NetworkInfo = map[string]inventory.Network{"home": {Name: "home", Subnet: "10.0.0.0/24", Gateway: "10.0.0.1"}}
	srv := &inv.Nodes[0]
	srv.Containers = []inventory.ContainerNetwork{{Name: "apps", Subnet: "172.29.0.0/24"}}
	srv.Uplinks = map[string]string{"home": "lan0"}
	srv.Instances = append([]inventory.Instance{{ID: "hub", Service: "ssserver", Runtime: platform.Docker,
		Containers: map[string]string{"apps": ""},
		Networks:   map[string]inventory.NetworkJoin{"home": {IP: "10.0.0.21", MAC: "02:00:00:00:00:21"}}}}, srv.Instances...)
	return inv
}

// Rule 48, and what rules 27, 28 and 47 say of a container on a network.
func TestValidate_NetworkJoins(t *testing.T) {
	join := func(ip, mac string) func(*inventory.Root) {
		return func(r *inventory.Root) {
			r.Nodes[0].Instances[0].Networks["home"] = inventory.NetworkJoin{IP: ip, MAC: mac}
		}
	}
	const mac = "02:00:00:00:00:21"
	tests := []struct {
		name string
		edit func(*inventory.Root)
		want string
	}{
		{"valid", func(*inventory.Root) {}, ""},
		{"undeclared uplink network", func(r *inventory.Root) { r.Nodes[0].Uplinks["lab"] = "lan1" }, `writes an uplink for network "lab", which networks.yaml does not declare`},
		{"device name", func(r *inventory.Root) { r.Nodes[0].Uplinks["home"] = "lan0; reboot" }, "is not a network device name"},
		{"device used twice", func(r *inventory.Root) { r.Nodes[0].Uplinks["internet"] = "lan0" }, `both use uplink "lan0"`},
		{"no uplink", func(r *inventory.Root) { r.Nodes[0].Uplinks = nil }, "writes no uplink for it"},
		{"host process", func(r *inventory.Root) { r.Nodes[0].Instances[0].Runtime = platform.Host }, "only a container is a member of its own"},
		{"no container network", func(r *inventory.Root) { r.Nodes[0].Instances[0].Containers = nil }, "is on no container network"},
		{"node's network", func(r *inventory.Root) {
			r.Nodes[0].Instances[0].Containers, r.Nodes[0].Instances[0].NetworkOf = nil, inventory.NetworkOfNode
		}, "uses its node's network and writes networks"},
		{"two networks", func(r *inventory.Root) {
			r.Nodes[0].Instances[0].Networks["internet"] = inventory.NetworkJoin{IP: "203.0.113.21", MAC: mac}
		}, "one default route"},
		{"no subnet", func(r *inventory.Root) { r.NetworkInfo = nil }, "needs a subnet and a gateway"},
		{"gateway address", join("10.0.0.1", mac), "is the network's gateway"},
		{"container network over the network", func(r *inventory.Root) { r.Nodes[0].Containers[0].Subnet = "10.0.0.128/25" }, `container network "apps" overlaps it`},
		{"port only devices reach", func(r *inventory.Root) {
			r.Nodes[0].Instances[0].Ports = inventory.PortsOf(map[string]int{"web": 8123})
		}, ""},
		{"port a route starts at", func(r *inventory.Root) {
			r.Nodes[0].Instances[0].Ports = inventory.PortsOf(map[string]int{"web": 8123})
			r.Routes["hub"] = inventory.Route{Hops: []string{"hub:web"}}
		}, `port "web" is published on 203.0.113.10`},
		{"port entered from another node", func(r *inventory.Root) {
			r.Nodes[0].Instances[0].Ports = inventory.PortsOf(map[string]int{"web": 8123})
			r.Routes["hub"] = inventory.Route{Hops: []string{"ss-relay:main", "hub:web"}}
		}, `port "web" is published on 203.0.113.10`},
		{"name on the node", func(r *inventory.Root) {
			r.Nodes[0].Instances[0].Ports = inventory.Ports{"web": {Number: 8123, Published: "hub.example.com", Names: []string{"hub.example.com"}}}
		}, `is published as hub.example.com, which leads to its node's address`},
		{"not an address", join("10.0.0", mac), "is not an IPv4 address"},
		{"IPv6", join("2001:db8::21", mac), "is not an IPv4 address"},
		{"outside the subnet", join("10.0.1.21", mac), "is outside 10.0.0.0/24"},
		{"no mac", join("10.0.0.21", ""), "is not one device's hardware address"},
		{"group mac", join("10.0.0.21", "03:00:00:00:00:21"), "is not one device's hardware address"},
		{"address of a host", func(r *inventory.Root) {
			r.Hosts = map[string]inventory.Host{"host-a": {Attachment: inventory.Attachment{Interfaces: map[string]inventory.Interface{
				"en": {MAC: "02:00:00:00:00:01", Addresses: map[string]inventory.InterfaceAddress{"v4": {Network: "home", IP: "10.0.0.21"}}}}}}}
		}, `on network "home", address 10.0.0.21 is held by`},
		{"mac of a device", func(r *inventory.Root) {
			r.Devices = map[string]inventory.Device{"switch-1": {Attachment: inventory.Attachment{Interfaces: map[string]inventory.Interface{
				"en": {MAC: mac, Addresses: map[string]inventory.InterfaceAddress{"v4": {Network: "home", IP: "10.0.0.2"}}}}}}}
		}, `on network "home", mac 02:00:00:00:00:21 is held by`},
		{"undeclared zone", func(r *inventory.Root) { r.Naming.ContainerZone = "vdev" }, `container_zone "vdev" is not one of zones`},
		{"id not a label", func(r *inventory.Root) {
			r.Naming = inventory.Naming{Domain: "example.com", Zones: map[string]inventory.Zone{"vdev": {}}, ContainerZone: "vdev"}
			r.Nodes[0].Instances[0].ID = "srv/the_hub"
		}, `"the_hub" is not a DNS label`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inv := joinedInventory()
			tt.edit(inv)
			got := validateInventory(inv, validManifests(), validExports(), derived(t, inv, validManifests()), nil)
			if tt.want == "" && len(got) != 0 || !containsSubstring(got, tt.want) && tt.want != "" {
				t.Fatalf("Validate = %v, want %q", messages(got), tt.want)
			}
		})
	}
}

// Members of one process are one container: one address, held once.
func TestValidate_NetworkJoinOfAProcess(t *testing.T) {
	inv := joinedInventory()
	srv := &inv.Nodes[0]
	srv.ProcessDecls = map[string]inventory.ProcessDecl{"both": {Service: "ssserver"}}
	srv.Instances[0].ID, srv.Instances[0].Process = "srv/one", "both"
	second := srv.Instances[0]
	second.ID, second.Ports = "srv/two", inventory.PortsOf(map[string]int{"other": 5000})
	srv.Instances = append(srv.Instances, second)
	inv.Routes, inv.Users, inv.Nodes[2].Overrides = nil, nil, nil
	if members := inv.ContainerMembers(); len(members) != 1 || members[0].ID() != "srv/both" {
		t.Fatalf("members = %+v", members)
	}
	check := func() []Issue {
		return validateInventory(inv, validManifests(), validExports(), derived(t, inv, validManifests()), nil)
	}
	if got := check(); containsSubstring(got, "differ in networks") || containsSubstring(got, "is held by") {
		t.Fatalf("Validate = %v", messages(got))
	}
	srv.Instances[len(srv.Instances)-1].Deploy = map[string]any{"account": "svc"}
	if got := check(); !containsSubstring(got, `instance "srv/two": deploy is of a whole program: write it on process "srv/both"`) {
		t.Fatalf("Validate = %v, want the deploy of a member refused", messages(got))
	}
	srv.Instances[len(srv.Instances)-1].Networks = nil
	if got := check(); !containsSubstring(got, "differ in networks") {
		t.Fatalf("Validate = %v, want members to differ", messages(got))
	}
}
