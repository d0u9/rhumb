package derive

import (
	"maps"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/inventory"
)

func interfaceName(n inventory.Naming, a inventory.Attached, iface string) string {
	if a.Alias == "" {
		return ""
	}
	name, _ := n.Name(a.Alias+"-"+iface, a.Zone)
	return name
}

func primaryName(n inventory.Naming, a inventory.Attached) string {
	name, _ := n.Name(a.Alias, a.Zone)
	return name
}

// attachedNames is every name interface iface of a publishes: its own,
// and a's when it is the primary interface.
func attachedNames(n inventory.Naming, a inventory.Attached, iface string) []string {
	var names []string
	if name := interfaceName(n, a, iface); name != "" {
		names = append(names, name)
	}
	if iface == a.Primary {
		if name := primaryName(n, a); name != "" {
			names = append(names, name)
		}
	}
	return names
}

// InterfaceNames is the names interface iface of the host or device owner
// publishes; none without an alias or for an owner that does not exist.
func (m *Model) InterfaceNames(owner, iface string) []string {
	inv := m.g.Inventory()
	a, ok := inv.AttachedByKey(owner)
	if !ok {
		return nil
	}
	return attachedNames(inv.Naming, a, iface)
}

// endpointName is the name host's endpoint on network takes its address
// from: the host's own when the endpoint is on its primary interface, else
// that interface's. Empty for a literal endpoint or a host without alias.
func endpointName(inv *inventory.Root, host, network string) string {
	from := inv.Hosts[host].Endpoints[network].From
	a, ok := inv.AttachedByKey(host)
	if from == nil || !ok {
		return ""
	}
	if from.Interface == a.Primary {
		return primaryName(inv.Naming, a)
	}
	return interfaceName(inv.Naming, a, from.Interface)
}

// addContainerNames adds each container on a network to that network's
// table: its instance's or process's name on the node, in the container zone.
func (t *nameTables) addContainerNames(inv *inventory.Root) {
	if inv.Naming.ContainerZone == "" {
		return
	}
	for _, m := range inv.ContainerMembers() {
		name, err := inv.Naming.Name(inventory.LocalName(m.Owner), inv.Naming.ContainerZone)
		if err != nil {
			continue // reported by validation.
		}
		if record, ok := addressName(name, m.Address, strings.TrimSuffix(m.Source, ".ip")); ok {
			t.add(m.Network, record)
		}
	}
}

// addAttachedNames adds each host and device address's names to the table
// of its network.
func (t *nameTables) addAttachedNames(inv *inventory.Root) {
	for _, a := range inv.Attached() {
		for _, iface := range slices.Sorted(maps.Keys(a.Interfaces)) {
			names := attachedNames(inv.Naming, a, iface)
			addresses := a.Interfaces[iface].Addresses
			for _, aid := range slices.Sorted(maps.Keys(addresses)) {
				source := strings.TrimSuffix(inventory.AddressSource(a.Source, iface, aid), ".ip")
				for _, name := range names {
					if record, ok := addressName(name, addresses[aid].IP, source); ok {
						t.add(addresses[aid].Network, record)
					}
				}
			}
		}
	}
}
