package inventory

import (
	"fmt"
	"net/netip"
)

// Prefix checks the declared subnet and gateway. The zero prefix is valid
// for networks without either declaration.
func (n Network) Prefix() (netip.Prefix, error) {
	if n.Subnet == "" {
		if n.Gateway != "" {
			return netip.Prefix{}, fmt.Errorf("network %q has a gateway but no subnet", n.Name)
		}
		return netip.Prefix{}, nil
	}
	prefix, err := netip.ParsePrefix(n.Subnet)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("network %q: subnet %q is not a CIDR prefix", n.Name, n.Subnet)
	}
	if n.Gateway != "" {
		if gw, err := netip.ParseAddr(n.Gateway); err != nil || !prefix.Contains(gw) {
			return prefix, fmt.Errorf("network %q: gateway %q is not an address inside %s", n.Name, n.Gateway, n.Subnet)
		}
	}
	return prefix, nil
}
