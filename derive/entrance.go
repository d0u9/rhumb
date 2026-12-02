package derive

import (
	"iter"
	"maps"
	"slices"

	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

// Entrance is where a published name receives connections for a port.
type Entrance struct {
	Hop        resolve.Hop
	Name, Node string
}

type routeEntrance struct {
	route string
	hop   resolve.Hop
	node  string
}

// indexRouteEntrances records the first hop of each route through a port.
// Keep route order so DNS can use the first named dispatch entrance.
func (m *Model) indexRouteEntrances() {
	m.routeEntrances = make(map[resolve.Hop][]routeEntrance)
	for _, route := range slices.Sorted(maps.Keys(m.g.Inventory().Routes)) {
		first, i := m.g.Entry(route)
		if first.Instance == "" {
			continue
		}
		_, node, _ := m.portOwner(first.Instance)
		entry := routeEntrance{route: route, hop: first, node: node.ID}
		seen := make(map[resolve.Hop]bool)
		for _, hop := range m.g.Hops(route)[i:] {
			if hop.Instance == "" || seen[hop] {
				continue
			}
			seen[hop] = true
			m.routeEntrances[hop] = append(m.routeEntrances[hop], entry)
		}
	}
}

func (m *Model) portOwner(id string) (inventory.Ports, inventory.Node, bool) {
	if p, n, ok := m.g.Program(id, resolve.IncludeBroken); ok {
		return p.Ports, n, true
	}
	if o, n, ok := m.g.Override(id, resolve.IncludeBroken); ok {
		return o.Ports, n, true
	}
	if p, n, ok := m.g.Process(id, resolve.IncludeBroken); ok {
		return p.Ports, n, true
	}
	return nil, inventory.Node{}, false
}

// Entrances gives the port's published endpoint followed by DNS aliases.
// The first entrance has an empty name when the port has no primary name.
func (m *Model) Entrances(instance, port string) []Entrance {
	ports, node, _ := m.portOwner(instance)
	p, ok := ports[port]
	if !ok {
		return nil
	}
	hop := resolve.Hop{Instance: instance, Port: port}
	at := Entrance{Hop: hop, Node: node.ID}
	for _, entry := range m.routeEntrances[hop] {
		if entry.hop != hop && m.DispatchesByName(entry.hop.Instance) {
			at.Hop, at.Node = entry.hop, entry.node
			break
		}
	}
	at.Name = p.Published
	out := []Entrance{at}
	names := p.Names
	if len(names) != 0 && names[0] == p.Published {
		names = names[1:]
	}
	for _, name := range names {
		at.Name = name
		out = append(out, at)
	}
	return out
}

// PublishedName is the first name a port is published under.
func (m *Model) PublishedName(instance, port string) string {
	if entries := m.Entrances(instance, port); len(entries) != 0 {
		return entries[0].Name
	}
	return ""
}

// PublishedOn is the name a caller reaching hop over network uses: the
// port's published name on the universal network, which is where a name is
// taken to resolve, and none on loopback or a private network, which was
// given the address it needs.
func (m *Model) PublishedOn(hop resolve.Hop, network string) string {
	if network == "" || network != m.g.Inventory().Universal {
		return ""
	}
	return m.PublishedName(hop.Instance, hop.Port)
}

// RouteEntrances yields each route and its first hop through this port.
// Migration reports all route ingress, including routes through relays.
func (m *Model) RouteEntrances(instance, port string) iter.Seq2[string, Entrance] {
	return func(yield func(string, Entrance) bool) {
		name := m.PublishedName(instance, port)
		for _, entry := range m.routeEntrances[resolve.Hop{Instance: instance, Port: port}] {
			if !yield(entry.route, Entrance{Hop: entry.hop, Node: entry.node, Name: name}) {
				return
			}
		}
	}
}
