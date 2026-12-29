package validate

import (
	"fmt"
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/internal/platform"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

// deviceName is what every system allows in a network device's name. The
// narrower rules of one system or runtime are its deployment's to check.
var deviceName = regexp.MustCompile(`^[^\s/[:cntrl:]]+$`)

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
		c.add("instance %q runs as a %s process and writes networks: only a container is a member of its own", inst.ID, platform.Host)
		return
	}
	if inst.OnNodeNetwork() {
		c.add("instance %q uses its node's network and writes networks: only a container with a network of its own is a member of one", inst.ID)
		return
	}
	if len(inst.Containers) == 0 {
		c.add("instance %q is on no container network, and writes networks: programs on its node reach it on one", inst.ID)
	}
	if len(inst.Networks) > 1 {
		c.add("instance %q writes %d networks: a container has one default route, so it is a member of one", inst.ID, len(inst.Networks))
	}
	c.checkPublishedJoin(inst.ID)
	for _, network := range slices.Sorted(maps.Keys(inst.Networks)) {
		where := fmt.Sprintf("instance %q on network %q", inst.ID, network)
		if _, ok := node.Uplinks[network]; !ok {
			c.add("%s: node %q writes no uplink for it", where, node.ID)
		}
		join, declared := inst.Networks[network], c.inv.Network(network)
		if declared.Subnet == "" || declared.Gateway == "" {
			c.add("%s: the network needs a subnet and a gateway", where)
		}
		c.checkJoinOverlap(where, declared, node.JoinedContainers(inst.Program))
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

// checkPublishedJoin reports a port of a container on a network that is also
// published on its node's address: a client there would get its answer from
// the container's own address, by the default route, and drop it. Loopback
// is the node itself, which the container answers on its container network.
// A name that enters at the container leads to that same address.
func (c *checkContext) checkPublishedJoin(id string) {
	mappings := c.model.Mappings(id)
	for _, port := range slices.Sorted(maps.Keys(mappings)) {
		for _, entry := range c.model.Entrances(id, port) {
			if entry.Name != "" && entry.Hop.Instance == id {
				c.add("instance %q writes networks, and its port %q is published as %s, which leads to its node's address: publish it through a proxy, or use the container's own name", id, port, entry.Name)
			}
		}
		for _, address := range mappings[port].Addresses {
			if address != derive.PublishLoopback {
				c.add("instance %q writes networks, and its port %q is published on %s: its answers leave by its own network, so only a program on a container network it joins, or on its node, can enter it", id, port, address)
			}
		}
	}
}

// checkJoinOverlap reports a container network the container joins whose
// range overlaps the network's: one address would have two ways out.
func (c *checkContext) checkJoinOverlap(where string, network inventory.Network, joined []inventory.ContainerNetwork) {
	outer, err := netip.ParsePrefix(network.Subnet)
	if err != nil {
		return // reported with the network.
	}
	for _, j := range joined {
		if inner, err := netip.ParsePrefix(j.Subnet); err == nil && inner.Overlaps(outer) {
			c.add("%s: container network %q overlaps it: %s and %s", where, j.Name, j.Subnet, network.Subnet)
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
