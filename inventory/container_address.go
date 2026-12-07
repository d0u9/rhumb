package inventory

import "net/netip"

// fixedContainerAddress is the result of checking an address on a bridge.
type fixedContainerAddress struct {
	IP      netip.Addr
	subnet  netip.Prefix
	Gateway bool
}

// FixedAddress checks the address against the network's declared range and gateway.
func (c ContainerNetwork) FixedAddress(address string) fixedContainerAddress {
	ip, _ := netip.ParseAddr(address)
	subnet, _ := netip.ParsePrefix(c.Subnet)
	gateway, _ := netip.ParseAddr(c.Gateway)
	return fixedContainerAddress{IP: ip, subnet: subnet, Gateway: ip.IsValid() && gateway.IsValid() && ip.Unmap() == gateway.Unmap()}
}

// Outside reports an address outside a known subnet.
func (a fixedContainerAddress) Outside() bool {
	return a.subnet.IsValid() && !a.subnet.Contains(a.IP)
}

// Usable reports a fixed host address within the declared subnet.
func (a fixedContainerAddress) Usable() bool {
	return a.IP.IsValid() && a.subnet.IsValid() && !a.Outside() && !a.Gateway
}
