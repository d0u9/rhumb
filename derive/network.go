package derive

import (
	"cmp"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

// programAddress is the address rule an edge follows, for a caller that is
// not an edge: a dial. See
// docs/inventory.md#dialling-a-service-that-is-not-on-a-route.
func programAddress(inv *inventory.Root, from inventory.Program, fromNode inventory.Node, to inventory.Program, toNode inventory.Node) (address, network string, err error) {
	address, network, _, err = resolveEndpoint(from, fromNode, to, toNode, inv.Networks, inv.Universal)
	return address, network, err
}

// resolveEndpoint is the address one instance dials another at: the other
// end's address in the innermost scope the two share. Two instances sharing a
// container network dial by the instance's name there, and container is the
// first they share in the node's order. Otherwise one node is loopback, and two nodes are resolveAddress.
//
// A container on a container network reaching anything on its own node off
// that network is the one pairing with no answer: loopback inside it is the
// container itself, and reaching the host takes a gateway this model does
// not carry. A container on no container network shares the host's, and
// dials loopback like a host process.
func resolveEndpoint(from inventory.Program, fromNode inventory.Node, to inventory.Program, toNode inventory.Node, networkPref []string, universal string) (address, network, container string, err error) {
	if fromNode.ID != toNode.ID {
		address, network, err = resolveAddress(fromNode, toNode, networkPref, universal)
		return address, network, "", err
	}
	if shared := toNode.SharedContainer(from, to); shared != "" {
		return inventory.LocalName(to.ID), "", shared, nil
	}
	if len(from.Containers) > 0 {
		return "", "", "", fmt.Errorf("%s is on container networks %s and %s shares none of them, so loopback inside it is the container itself: put both on one of %s's containers",
			from.ID, strings.Join(from.ContainerNames(), ", "), to.ID, fromNode.ID)
	}
	return "127.0.0.1", "", "", nil
}

// Name is a backend-neutral DNS record. Source identifies its authored origin.
type Name struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Value  string `json:"value"`
	Source string `json:"source"`
	// External permits a domain endpoint to terminate outside the authored table.
	External bool `json:"-"`
}

// names is every network's name table, in name order, and the conflicts
// rule 30 reports: duplicate names and invalid CNAME graphs on a network. See
// docs/inventory.md#names-on-a-network.
//
// A domain endpoint produces a CNAME to that explicit external hostname.
func (m *Model) names() (map[string][]Name, []string) {
	g := m.g
	inv := g.Inventory()
	tables := newNameTables("network")
	add := tables.add

	for _, n := range inv.Nodes {
		if n.Broken != "" {
			continue
		}
		for inst := range g.Programs(n) {
			for port := range inst.Ports {
				for _, entry := range m.Entrances(inst.ID, port) {
					name := entry.Name
					if name == "" {
						continue
					}
					at, _ := g.Node(entry.Node, resolve.SkipBroken)
					for network, addr := range at.Networks {
						// The canonical domain endpoint is already maintained externally.
						if inventory.ValidDNSName(addr) && inventory.CanonicalName(name) == inventory.CanonicalName(addr) {
							continue
						}
						record := Name{Name: name, Source: inst.ID + ":" + port}
						h := inv.Hosts[at.Host]
						endpoint := h.Endpoints[network]
						var matches []string
						for device, refs := range h.Names {
							for _, ref := range refs {
								if ref.Endpoint == network || (ref.Endpoint == "" && endpoint.From != nil && ref.Interface == endpoint.From.Interface && ref.Address == endpoint.From.Address) {
									matches = append(matches, inventory.CanonicalName(device))
									break
								}
							}
						}
						slices.Sort(matches)
						if len(matches) > 1 {
							tables.conflicts = append(tables.conflicts, fmt.Sprintf("%s: endpoint on network %q matches multiple device names: %s", record.Source, network, strings.Join(matches, ", ")))
							continue
						}
						if len(matches) == 1 {
							record.Type, record.Value = "CNAME", matches[0]
						} else {
							var ok bool
							record, ok = addressName(name, addr, record.Source)
							if !ok {
								if !inventory.ValidDNSName(addr) {
									continue
								}
								record = Name{Name: name, Type: "CNAME", Value: addr, Source: inst.ID + ":" + port, External: true}
							}
						}
						tables.addPublished(network, record)
					}
				}
			}
		}
	}
	for _, member := range inv.NetworkMembers() {
		for _, name := range member.Names {
			if record, ok := addressName(name, member.Address, strings.TrimSuffix(member.Source, ".ip")+".names"); ok {
				add(member.Network, record)
			}
		}
	}
	tables.addDeviceNames(inv)
	tables.addAliases(inv.Names)
	return tables.result()
}

// containerNames is the name table of each container network on one node,
// and the conflicts rule 30 reports there. A name enters a container
// network's table when the instance answering to it — the proxy in front of
// the port, or the port's own instance when nothing fronts it — joins that
// network at a fixed address. An address the runtime assigns is no record a
// resolver can hold. See docs/inventory.md#names-on-a-network.
//
// A container network is a scope inside its node, so the tables are the
// node's own: two nodes may each list a network of one name.
func (m *Model) containerNames(nodeID string) (map[string][]Name, []string) {
	tables := newNameTables("container network")
	for _, route := range slices.Sorted(maps.Keys(m.g.Inventory().Routes)) {
		entry, _ := m.g.Entry(route)
		answering, owner, ok := m.g.Program(entry.Instance, resolve.SkipBroken)
		if !ok || owner.ID != nodeID {
			continue
		}
		for _, scope := range m.g.RouteSourceScopes(route) {
			if scope.Kind != resolve.ContainerScope {
				continue
			}
			network := scope.Name
			address := answering.Containers[network]
			for _, name := range m.RouteDNSNames(route) {
				if record, ok := addressName(name, address, entry.Instance+":"+entry.Port); ok {
					tables.addOnce(network, record)
				}
			}
		}
	}
	return tables.result()
}

// nameTables collects name tables keyed by network, keeping the first
// record and reporting every duplicate name as a conflict. kind
// is how a conflict names the table's key.
type nameTables struct {
	kind          string
	byKey         map[string]map[string]Name
	conflicts     []string
	publishedSeen map[[3]string]bool
}

func newNameTables(kind string) *nameTables {
	return &nameTables{kind: kind, byKey: map[string]map[string]Name{}}
}

// Several published ports may describe the same DNS record, including process members.
func (t *nameTables) addPublished(key string, n Name) {
	if t.publishedSeen == nil {
		t.publishedSeen = map[[3]string]bool{}
	}
	declaration := [3]string{key, inventory.CanonicalName(n.Name), n.Source}
	if t.publishedSeen[declaration] {
		t.conflicts = append(t.conflicts, fmt.Sprintf("on %s %q, duplicate name %q at %s", t.kind, key, n.Name, n.Source))
		return
	}
	t.publishedSeen[declaration] = true
	prev, exists := t.byKey[key][inventory.CanonicalName(n.Name)]
	value := n.Value
	if n.Type == "CNAME" {
		value = inventory.CanonicalName(value)
	}
	if exists && prev.Type == n.Type && prev.Value == value {
		if n.Source < prev.Source {
			prev.Source = n.Source
			t.byKey[key][prev.Name] = prev
		}
		return
	}
	t.add(key, n)
}

// addOnce adds n unless the table already holds the same record: several
// routes entering one port on one network each produce it.
func (t *nameTables) addOnce(key string, n Name) {
	if prev, ok := t.byKey[key][inventory.CanonicalName(n.Name)]; ok && prev.Type == n.Type && prev.Value == n.Value {
		return
	}
	t.add(key, n)
}

func (t *nameTables) add(key string, n Name) {
	n.Name = inventory.CanonicalName(n.Name)
	if !inventory.ValidDNSName(n.Name) {
		t.conflicts = append(t.conflicts, fmt.Sprintf("%s: invalid DNS name %q", n.Source, n.Name))
		return
	}
	if n.Type == "CNAME" {
		n.Value = inventory.CanonicalName(n.Value)
	}
	table := t.byKey[key]
	if table == nil {
		table = map[string]Name{}
		t.byKey[key] = table
	}
	if prev, ok := table[n.Name]; ok {
		t.conflicts = append(t.conflicts, fmt.Sprintf("on %s %q, duplicate name %q resolves to %s (%s) and %s (%s)",
			t.kind, key, n.Name, prev.Type+" "+prev.Value, prev.Source, n.Type+" "+n.Value, n.Source))
		return
	}
	table[n.Name] = n
}

func (t *nameTables) result() (map[string][]Name, []string) {
	out := map[string][]Name{}
	for key, table := range t.byKey {
		list := make([]Name, 0, len(table))
		for _, n := range table {
			list = append(list, n)
		}
		slices.SortFunc(list, func(a, b Name) int { return cmp.Compare(a.Name, b.Name) })
		_, issues := resolveNames(list, false)
		for _, issue := range issues {
			t.conflicts = append(t.conflicts, fmt.Sprintf("on %s %q: %s", t.kind, key, issue))
		}
		out[key] = list
	}
	slices.Sort(t.conflicts)
	return out, t.conflicts
}

// Reservation is one line of what a network's router is given: a member
// with a hardware address, and the address it is to receive.
type Reservation struct {
	Host, Interface, AddressID string
	ID                         string
	Address                    string
	MAC                        string
}

// reservations collects explicit interface reservations,
// in address order. See docs/inventory.md#device-network-inventory.
func reservations(inv *inventory.Root, network string) []Reservation {
	var out []Reservation
	for _, m := range inv.NetworkMembers() {
		if m.Network != network || !m.Reservation {
			continue
		}
		out = append(out, Reservation{ID: m.Host + "/" + m.Interface + "/" + m.AddressID, Address: m.Address, MAC: m.MAC, Host: m.Host, Interface: m.Interface, AddressID: m.AddressID})
	}

	slices.SortFunc(out, func(a, b Reservation) int {
		addrA, errA := netip.ParseAddr(a.Address)
		addrB, errB := netip.ParseAddr(b.Address)
		if errA == nil && errB == nil && addrA != addrB {
			return addrA.Compare(addrB)
		}
		return cmp.Compare(a.Address+a.ID, b.Address+b.ID)
	})
	return out
}
