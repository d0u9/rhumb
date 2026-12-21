package validate

import (
	"fmt"
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

// deviceName is a network device's name as Linux allows it, less the
// characters a container runtime reads as something else: a dot asks Docker
// for a VLAN device it makes itself.
var deviceName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,14}$`)

// ruleNetworkJoins checks each node's uplinks and each container that is a
// member of a network. That the address is inside the subnet and held once
// is checked with every other member's, by checkNetworkMembers.
func ruleNetworkJoins(c *checkContext) {
	c.reportUnresolved(resolve.TargetNetwork, ownerSays("%s writes an uplink for network %q, which networks.yaml does not declare"), "Node.Uplinks")
	for _, id := range c.nodeIDsInOrder {
		c.checkUplinkDevices(c.nodeByID[id])
	}
	for _, id := range c.realIDs {
		if inst, node, ok := c.g.Instance(id, resolve.SkipBroken); ok && len(inst.Networks) > 0 {
			c.checkNetworkJoins(inst, node)
		}
	}
}

func (c *checkContext) checkUplinkDevices(n inventory.Node) {
	held := map[string]string{}
	for _, network := range slices.Sorted(maps.Keys(n.Uplinks)) {
		device := n.Uplinks[network]
		if !deviceName.MatchString(device) {
			c.add("node %q: uplink of network %q: %q is not a network device name", n.ID, network, device)
			continue
		}
		if prior, ok := held[device]; ok {
			c.add("node %q: networks %q and %q both use uplink %q, which carries one", n.ID, prior, network, device)
		}
		held[device] = network
	}
}

func (c *checkContext) checkNetworkJoins(inst *inventory.Instance, node inventory.Node) {
	if !inst.Containerised() {
		c.add("instance %q runs as a %s process and writes networks: only a container is a member of its own", inst.ID, inventory.RuntimeHost)
		return
	}
	if len(inst.Containers) == 0 {
		c.add("instance %q is on no container network, so it shares its node's network and cannot be a member of its own", inst.ID)
	}
	if len(inst.Networks) > 1 {
		c.add("instance %q writes %d networks: a container has one default route, so it is a member of one", inst.ID, len(inst.Networks))
	}
	for _, network := range slices.Sorted(maps.Keys(inst.Networks)) {
		where := fmt.Sprintf("instance %q on network %q", inst.ID, network)
		if _, ok := node.Uplinks[network]; !ok {
			c.add("%s: node %q writes no uplink for it", where, node.ID)
		}
		join, declared := inst.Networks[network], c.inv.Network(network)
		if declared.Subnet == "" || declared.Gateway == "" {
			c.add("%s: the network needs a subnet and a gateway", where)
		}
		ip, err := netip.ParseAddr(join.IP)
		gateway, _ := netip.ParseAddr(declared.Gateway)
		switch {
		case err != nil || !ip.Is4():
			c.add("%s: ip %q is not an IPv4 address", where, join.IP)
		case ip == gateway:
			c.add("%s: ip %s is the network's gateway", where, join.IP)
		}
		if !stationMAC(join.MAC) {
			c.add("%s: mac %q is not one device's hardware address", where, join.MAC)
		}
	}
}

// stationMAC reports an address one device can hold: well formed, not a
// group address, whose first octet is odd, and not all zero.
func stationMAC(mac string) bool {
	if !validMAC(mac) || strings.Trim(mac, "0:") == "" {
		return false
	}
	first, _ := strconv.ParseUint(mac[:2], 16, 8)
	return first&1 == 0
}
