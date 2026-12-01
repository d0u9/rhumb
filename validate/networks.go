package validate

import (
	"cmp"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

func ruleContainerNetworks(c *checkContext) {
	checkContainerDeclarations(c)
	checkContainerMembership(c)
}

func checkContainerDeclarations(c *checkContext) {
	add := c.add
	nodeIDsInOrder := c.nodeIDsInOrder
	nodeByID := c.nodeByID
	for _, nodeID := range nodeIDsInOrder {
		n := nodeByID[nodeID]
		seen := map[string]bool{}
		var prefixes []netip.Prefix
		var names []string
		for _, c := range n.Containers {
			if c.Name == "" {
				add("node %q: a container network has no name", n.ID)
				continue
			}
			if seen[c.Name] {
				add("node %q: container network %q is listed twice", n.ID, c.Name)
			}
			seen[c.Name] = true
			prefix, err := netip.ParsePrefix(c.Subnet)
			if err != nil {
				add("node %q: container network %q: subnet %q is not a CIDR prefix", n.ID, c.Name, c.Subnet)
				continue
			}
			if c.Gateway != "" {
				if gw, err := netip.ParseAddr(c.Gateway); err != nil || !prefix.Contains(gw) {
					add("node %q: container network %q: gateway %q is not an address inside %s", n.ID, c.Name, c.Gateway, c.Subnet)
				}
			}
			for i, other := range prefixes {
				if other.Overlaps(prefix) {
					add("node %q: container networks %q and %q overlap: %s and %s", n.ID, names[i], c.Name, other, prefix)
				}
			}
			prefixes = append(prefixes, prefix)
			names = append(names, c.Name)
		}
	}
}

func checkContainerMembership(c *checkContext) {
	add := c.add
	realIDs := c.realIDs
	nodeByID := c.nodeByID
	g := c.g
	held := map[[3]string][]string{}
	for _, id := range realIDs {
		inst, instanceNode, ok := g.Instance(id, resolve.SkipBroken)
		if !ok {
			continue // A process copies its members' container facts.
		}
		if !inst.Containerised() {
			if len(inst.Containers) > 0 {
				add("instance %q runs as a %s process and names container networks %s: only a container joins one",
					id, inventory.RuntimeHost, strings.Join(inst.ContainerNames(), ", "))
			}
			continue
		}
		if inst.Bind != "" && inst.Bind != inventory.ContainerBind {
			add("instance %q runs in a container and binds %q: inside a container only %q is reachable, and what the host publishes is derived from the edges into it",
				id, inst.Bind, inventory.ContainerBind)
		}
		node := nodeByID[instanceNode.ID]
		byName := map[string]inventory.ContainerNetwork{}
		for _, c := range node.Containers {
			byName[c.Name] = c
		}
		for _, name := range inst.ContainerNames() {
			c, ok := byName[name]
			if !ok {
				add("instance %q joins container network %q, which node %q does not list in `containers`",
					id, name, instanceNode.ID)
				continue
			}
			address := inst.Containers[name]
			if address == "" {
				continue
			}
			a, err := netip.ParseAddr(address)
			if err != nil {
				add("instance %q: address %q on container network %q is not an IP address", id, address, name)
				continue
			}
			if prefix, err := netip.ParsePrefix(c.Subnet); err == nil && !prefix.Contains(a) {
				add("instance %q: address %s on container network %q is outside its subnet %s", id, address, name, c.Subnet)
			}
			if c.Gateway != "" && canonicalAddress(c.Gateway) == canonicalAddress(address) {
				add("instance %q: address %s on container network %q is the network's gateway", id, address, name)
			}
			owner := id
			if node.HasProcess(inst.Process) {
				owner = instanceNode.ID + inventory.QualifiedSep + inst.Process
			}
			key := [3]string{instanceNode.ID, name, canonicalAddress(address)}
			owners := held[key]
			if slices.Contains(owners, owner) {
				continue
			}
			if len(owners) > 0 {
				add("instances %q and %q both hold %s on container network %q", owners[0], owner, address, name)
			}
			held[key] = append(owners, owner)
		}
	}
}

func (c *checkContext) checkNetworkPrefixes() map[string]netip.Prefix {
	inv := c.inv
	prefixes := map[string]netip.Prefix{}
	for _, name := range inv.Networks {
		n := inv.NetworkInfo[name]
		if n.Subnet == "" {
			if n.Gateway != "" {
				c.add("network %q has a gateway but no subnet", name)
			}
			continue
		}
		prefix, err := netip.ParsePrefix(n.Subnet)
		if err != nil {
			c.add("network %q: subnet %q is not a CIDR prefix", name, n.Subnet)
			continue
		}
		prefixes[name] = prefix
		if n.Gateway != "" {
			if gw, err := netip.ParseAddr(n.Gateway); err != nil || !prefix.Contains(gw) {
				c.add("network %q: gateway %q is not an address inside %s", name, n.Gateway, n.Subnet)
			}
		}
	}

	return prefixes
}

type member struct{ id, owner, network, address, mac string }

func (c *checkContext) checkNetworkMembers(prefixes map[string]netip.Prefix) {
	inv := c.inv
	var members []member
	for _, m := range inv.NetworkMembers() {
		id := "host " + strconv.Quote(m.Host) + " interface " + strconv.Quote(m.Interface) + " address " + strconv.Quote(m.AddressID)
		owner := m.Host + "/" + m.Interface
		if !slices.Contains(inv.Networks, m.Network) && m.Network != inv.Universal {
			c.add("%s names network %q, which networks.yaml does not declare", id, m.Network)
		}
		addr := m.Address
		if a, err := netip.ParseAddr(addr); err == nil {
			addr = a.Unmap().String()
		} else if m.Host != "" {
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
	if problem := c.inv.ParseProblem(inventory.HostsFilename); problem != "" {
		c.add("hosts.yaml will not parse: %s", problem)
	}
	if problem := c.inv.ParseProblem(inventory.NamesFilename); problem != "" {
		c.add("names.yaml will not parse: %s", problem)
	}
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
