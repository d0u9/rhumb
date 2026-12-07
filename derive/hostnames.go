package derive

import (
	"maps"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/inventory"
)

// named reports whether a publishes names: it has an alias and a zone.
// One without a zone is what rule 47 reports, not a broken name.
func named(a inventory.Attached) bool { return a.Alias != "" && a.Zone != "" }

// interfaceName is <alias>-<iface>.<zone>.<domain>, what interface iface
// of a publishes; empty when a is not named.
func interfaceName(n inventory.Naming, a inventory.Attached, iface string) string {
	if !named(a) {
		return ""
	}
	return a.Alias + "-" + iface + "." + a.Zone + "." + n.Domain
}

// primaryName is <alias>.<zone>.<domain>, what a's primary interface also
// publishes; empty when a is not named.
func primaryName(n inventory.Naming, a inventory.Attached) string {
	if !named(a) {
		return ""
	}
	return a.Alias + "." + a.Zone + "." + n.Domain
}

// attachedNames is every name interface iface of a publishes: its own,
// and a's when it is the primary interface.
func attachedNames(n inventory.Naming, a inventory.Attached, iface string) []string {
	if !named(a) {
		return nil
	}
	names := []string{interfaceName(n, a, iface)}
	if iface == a.Primary {
		names = append(names, primaryName(n, a))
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
