package validate

import (
	"cmp"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/internal/platform"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

func ruleContainerNetworks(c *checkContext) {
	checkContainerDeclarations(c)
	checkContainerMembership(c)
	for _, problem := range c.g.ContainerRouterProblems() {
		c.add("%s", problem.Message)
	}
}

func checkContainerDeclarations(c *checkContext) {
	for _, nodeID := range c.nodeIDsInOrder {
		n := c.nodeByID[nodeID]
		seen := map[string]bool{}
		var prefixes []netip.Prefix
		var names []string
		for _, network := range n.Containers {
			if network.Name == "" {
				c.add("node %q: a container network has no name", n.ID)
				continue
			}
			if seen[network.Name] {
				c.add("node %q: container network %q is listed twice", n.ID, network.Name)
			}
			seen[network.Name] = true
			prefix, err := netip.ParsePrefix(network.Subnet)
			if err != nil {
				c.add("node %q: container network %q: subnet %q is not a CIDR prefix", n.ID, network.Name, network.Subnet)
				continue
			}
			if network.Gateway != "" {
				if gw, err := netip.ParseAddr(network.Gateway); err != nil || !prefix.Contains(gw) {
					c.add("node %q: container network %q: gateway %q is not an address inside %s", n.ID, network.Name, network.Gateway, network.Subnet)
				}
			}
			for i, other := range prefixes {
				if other.Overlaps(prefix) {
					c.add("node %q: container networks %q and %q overlap: %s and %s", n.ID, names[i], network.Name, other, prefix)
				}
			}
			prefixes = append(prefixes, prefix)
			names = append(names, network.Name)
		}
	}
}

// checkNetworkOf reports whose network an instance says it uses, when that is not
// one it can, and a bind that leaves out an address a caller dials.
func (c *checkContext) checkNetworkOf(inst inventory.Instance, node inventory.Node) {
	switch {
	case inst.NetworkOf == "":
	case inst.NetworkOf != inventory.NetworkOfNode:
		c.add("instance %q: network_of %q is not %s, the one value it takes", inst.ID, inst.NetworkOf, inventory.NetworkOfNode)
	case !inst.Containerised():
		c.add("instance %q runs as a %s process and writes network_of: it is on its node's network already", inst.ID, platform.Host)
	case len(inst.Containers) > 0:
		c.add("instance %q uses its node's network and names container networks %s: it can join none",
			inst.ID, strings.Join(inst.ContainerNames(), ", "))
	}
	if inst.OnNodeNetwork() {
		c.checkBindReached(inst, node)
	}
}

// checkBindReached reports a program on its node's network whose bind leaves out
// an address a caller the inventory knows dials. A node's address on a network may
// be one its machine does not hold, behind a translation, so of those only a
// loopback bind is told.
func (c *checkContext) checkBindReached(inst inventory.Instance, node inventory.Node) {
	bind, err := netip.ParseAddr(inst.Bind)
	if err != nil || bind.IsUnspecified() {
		return
	}
	bind = bind.Unmap()
	for _, port := range slices.Sorted(maps.Keys(inst.Ports)) {
		for _, address := range c.model.CallerAddresses(inst.ID, port) {
			ip, err := netip.ParseAddr(address)
			own := ip.IsLoopback() || slices.ContainsFunc(node.Containers, func(n inventory.ContainerNetwork) bool { return n.Gateway == address })
			if err == nil && ip != bind && (own || bind.IsLoopback()) {
				c.add("instance %q binds %s, and its port %q is dialled at %s: leave bind out, or write one that covers it", inst.ID, inst.Bind, port, address)
			}
		}
	}
}

func checkContainerMembership(c *checkContext) {
	c.reportUnresolved(resolve.TargetContainerNetwork, func(r resolve.Ref) string {
		return fmt.Sprintf("%s joins container network %q, which node %q does not list in `containers`", r.Owner, r.Value, r.Scope)
	}, "Program.Containers")
	held := map[[3]string][]string{}
	for _, id := range c.realIDs {
		inst, instanceNode, ok := c.g.Instance(id, resolve.SkipBroken)
		if !ok {
			continue // A process copies its members' container facts.
		}
		c.checkNetworkOf(*inst, instanceNode)
		if inst.Containerised() && inst.OnNodeNetwork() {
			continue
		}
		if !inst.Containerised() {
			if len(inst.Containers) > 0 {
				c.add("instance %q runs as a %s process and names container networks %s: only a container joins one",
					id, platform.Host, strings.Join(inst.ContainerNames(), ", "))
			}
			continue
		}
		if inst.Bind != "" && inst.Bind != inventory.ContainerBind {
			c.add("instance %q runs in a container and binds %q: inside a container only %q is reachable, and what the host publishes is derived from the edges into it",
				id, inst.Bind, inventory.ContainerBind)
		}
		node := c.nodeByID[instanceNode.ID]
		byName := map[string]inventory.ContainerNetwork{}
		for _, network := range node.Containers {
			byName[network.Name] = network
		}
		for _, name := range inst.ContainerNames() {
			network, ok := byName[name]
			if !ok {
				continue // reported by reportUnresolved.
			}
			address := inst.Containers[name]
			if address == "" {
				continue
			}
			fixed := network.FixedAddress(address)
			if !fixed.IP.IsValid() {
				c.add("instance %q: address %q on container network %q is not an IP address", id, address, name)
				continue
			}
			if fixed.Outside() {
				c.add("instance %q: address %s on container network %q is outside its subnet %s", id, address, name, network.Subnet)
			}
			if fixed.Gateway {
				c.add("instance %q: address %s on container network %q is the network's gateway", id, address, name)
			}
			owner := node.RunsAs(*inst)
			key := [3]string{instanceNode.ID, name, canonicalAddress(address)}
			owners := held[key]
			if slices.Contains(owners, owner) {
				continue
			}
			if len(owners) > 0 {
				c.add("instances %q and %q both hold %s on container network %q", owners[0], owner, address, name)
			}
			held[key] = append(owners, owner)
		}
	}
}

func (c *checkContext) checkNetworkPrefixes() map[string]netip.Prefix {
	prefixes := map[string]netip.Prefix{}
	for _, name := range c.inv.Networks {
		prefix, err := c.inv.Network(name).Prefix()
		if err != nil {
			c.add("%s", err)
		}
		if prefix.IsValid() {
			prefixes[name] = prefix
		}
	}

	return prefixes
}

type member struct{ id, owner, network, address, mac string }

func (c *checkContext) checkNetworkMembers(prefixes map[string]netip.Prefix) {
	var members []member
	for _, m := range c.inv.NetworkMembers() {
		id := strings.TrimSuffix(m.Source, ".ip")
		owner := strings.TrimSuffix(m.Owner+"/"+m.Interface, "/")
		if !slices.Contains(c.inv.Networks, m.Network) && m.Network != c.inv.Universal {
			c.add("%s names network %q, which networks.yaml does not declare", id, m.Network)
		}
		addr := m.Address
		if a, err := netip.ParseAddr(addr); err == nil {
			addr = a.Unmap().String()
		} else {
			c.add("%s: address %q is not an IP address", id, addr)
		}
		members = append(members, member{id, owner, m.Network, addr, inventory.NormalizeMAC(m.MAC)})
	}
	slices.SortFunc(members, func(a, b member) int {
		return cmp.Or(cmp.Compare(a.network, b.network), cmp.Compare(a.id, b.id))
	})
	addrHeld := map[[2]string]string{}
	macHeld := map[[2]string]string{}
	for _, m := range members {
		if prefix, ok := prefixes[m.network]; ok {
			if a, err := netip.ParseAddr(m.address); err == nil && !prefix.Contains(a) {
				c.add("%s: address %s on network %q is outside %s", m.id, m.address, m.network, prefix)
			}
		}
		if prev, ok := addrHeld[[2]string{m.network, m.address}]; ok {
			c.add("on network %q, address %s is held by %s and %s", m.network, m.address, prev, m.id)
		} else {
			addrHeld[[2]string{m.network, m.address}] = m.id
		}
		if m.mac == "" {
			continue
		}
		if !validMAC(m.mac) {
			c.add("%s: mac %q on network %q is not six colon-separated octets", m.id, m.mac, m.network)
		}
		if prev, ok := macHeld[[2]string{m.network, m.mac}]; ok && prev != m.owner {
			c.add("on network %q, mac %s is held by %s and %s", m.network, m.mac, prev, m.owner)
		} else {
			macHeld[[2]string{m.network, m.mac}] = m.owner
		}
	}
}

func ruleNetworksHostsAndDNS(c *checkContext) {
	prefixes := c.checkNetworkPrefixes()
	checkHosts(c)
	c.checkNetworkMembers(prefixes)
	checkDNSRecords(c)
}

func checkDNSRecords(c *checkContext) {
	_, conflicts := c.model.Names()
	for _, conflict := range conflicts {
		c.add("%s", conflict)
	}
	for _, id := range c.nodeIDsInOrder {
		_, conflicts := c.model.ContainerNames(id)
		for _, conflict := range conflicts {
			c.add("node %q: %s", id, conflict)
		}
	}
}
