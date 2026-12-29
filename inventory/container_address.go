package inventory

import (
	"net/netip"
	"slices"
)

// containerAddress is a fixed address checked against the container
// network it is held on.
type containerAddress struct {
	// IP is the address, invalid when it does not parse.
	IP netip.Addr
	// Subnet is the network's declared prefix, invalid when it has none.
	Subnet netip.Prefix
	// Gateway says the address is the network's gateway.
	Gateway bool
}

// FixedAddress checks the address against the network's declared range and gateway.
func (c ContainerNetwork) FixedAddress(address string) containerAddress {
	ip, _ := netip.ParseAddr(address)
	subnet, _ := netip.ParsePrefix(c.Subnet)
	gateway, _ := netip.ParseAddr(c.Gateway)
	return containerAddress{IP: ip, Subnet: subnet, Gateway: ip.IsValid() && gateway.IsValid() && ip.Unmap() == gateway.Unmap()}
}

// Outside reports an address outside a known subnet.
func (a containerAddress) Outside() bool {
	return a.Subnet.IsValid() && !a.Subnet.Contains(a.IP)
}

// Usable reports a fixed host address within the declared subnet.
func (a containerAddress) Usable() bool {
	return a.IP.IsValid() && a.Subnet.IsValid() && !a.Outside() && !a.Gateway
}

// GatewaysAt is the container networks of n, in its order, whose gateway is one of
// addresses, however either spells it: where a container there reaches n itself.
func (n Node) GatewaysAt(addresses ...string) []ContainerNetwork {
	var out []ContainerNetwork
	for _, c := range n.Containers {
		gateway, err := netip.ParseAddr(c.Gateway)
		if err == nil && slices.ContainsFunc(addresses, func(address string) bool {
			ip, err := netip.ParseAddr(address)
			return err == nil && ip.Unmap() == gateway.Unmap()
		}) {
			out = append(out, c)
		}
	}
	return out
}
