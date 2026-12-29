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
		if !m.sharedSite(entry, hop) {
			continue
		}
		if entry.hop != hop && m.DispatchesByName(entry.hop.Instance) {
			at.Hop, at.Node = entry.hop, entry.node
			break
		}
	}
	at = m.dnsEntrance(at)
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
func (m *Model) PublishedOn(route string, hop resolve.Hop, network string) string {
	if network == "" || network != m.g.Inventory().Universal {
		return ""
	}
	return m.RouteNameAt(route, hop)
}

// RouteNameAt is the name route's clients use at hop. A route's selected
// name holds at its entry and, through a proxy dispatching by name, at the
// hop the proxy hands it to. Anywhere else, and for no route, it is hop's own
// published name.
func (m *Model) RouteNameAt(route string, hop resolve.Hop) string {
	if name := m.g.RouteName(route); name != "" && m.routeSelectsAt(route, hop) {
		return name
	}
	return m.PublishedName(hop.Instance, hop.Port)
}

// routeSelectsAt reports whether route's selected name applies at hop.
func (m *Model) routeSelectsAt(route string, hop resolve.Hop) bool {
	hops := m.g.Hops(route)
	entry, at := m.g.Entry(route)
	if hop == entry {
		return true
	}
	return at+1 < len(hops) && hops[at+1] == hop && m.DispatchesByName(entry.Instance)
}

// RouteEntrances yields each route and its first hop through this port.
// Migration reports all route ingress, including routes through relays.
func (m *Model) RouteEntrances(instance, port string) iter.Seq2[string, Entrance] {
	return func(yield func(string, Entrance) bool) {
		name := m.PublishedName(instance, port)
		for _, entry := range m.routeEntrances[resolve.Hop{Instance: instance, Port: port}] {
			at := Entrance{Hop: entry.hop, Node: entry.node, Name: name}
			if m.sharedSite(entry, resolve.Hop{Instance: instance, Port: port}) {
				at = m.dnsEntrance(at)
			}
			if !yield(entry.route, at) {
				return
			}
		}
	}
}

// RouteEntryNames returns the names selected by a route at its ingress.
func (m *Model) RouteEntryNames(route string) []string {
	if name := m.g.RouteName(route); name != "" {
		return []string{name}
	}
	hop, _ := m.g.Entry(route)
	return m.portNames(hop)
}

// RouteDNSNames returns the names served by a route. An unnamed route
// through a name-dispatching proxy serves its backend's names. The proxy's
// own names belong to routes serving them directly or selecting them explicitly.
func (m *Model) RouteDNSNames(route string) []string {
	entry, _ := m.g.Entry(route)
	if owner := m.routeDNSPort(route); owner != entry {
		return m.portNames(owner)
	}
	return m.RouteEntryNames(route)
}

// An explicit selection belongs to the entry. Only an unnamed proxy
// route takes its DNS records from the next port.
func (m *Model) routeDNSPort(route string) resolve.Hop {
	entry, at := m.g.Entry(route)
	hops := m.g.Hops(route)
	if m.g.RouteName(route) == "" && at+1 < len(hops) && m.DispatchesByName(entry.Instance) {
		return hops[at+1]
	}
	return entry
}

func (m *Model) portNames(hop resolve.Hop) []string {
	var names []string
	for _, item := range m.Entrances(hop.Instance, hop.Port) {
		if item.Name != "" {
			names = append(names, item.Name)
		}
	}
	return names
}

// PublishedScopes lists the scopes of every route whose clients use name at
// this port: at an entrance, the names the route serves; further in, the
// name the route reaches it at.
func (m *Model) PublishedScopes(instance, port, name string) []resolve.Scope {
	hop := resolve.Hop{Instance: instance, Port: port}
	var result []resolve.Scope
	owner := m.siteOwner(instance, port)
	hop.Instance = owner
	for _, ingress := range m.routeEntrances[hop] {
		served := m.RouteNameAt(ingress.route, hop) == name
		if ingress.hop == hop {
			served = slices.Contains(m.RouteDNSNames(ingress.route), name)
		}
		if served {
			result = unionRouteScopes(result, m.entryScopes(instance, ingress.route))
		}
	}
	return result
}

// routePublicNames is every name a route selects for this port behind a
// proxy dispatching by name, in route order.
func (m *Model) routePublicNames(instance, port string) []string {
	hop := resolve.Hop{Instance: instance, Port: port}
	var names []string
	for _, ingress := range m.routeEntrances[hop] {
		if name := m.g.RouteName(ingress.route); name != "" && ingress.hop != hop &&
			m.routeSelectsAt(ingress.route, hop) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// PublicName is the first name this port is reached at: one a route
// selects for it, else its own published name.
func (m *Model) PublicName(instance, port string) string {
	instance = m.siteOwner(instance, port)
	if names := m.routePublicNames(instance, port); len(names) > 0 {
		return names[0]
	}
	return m.PublishedName(instance, port)
}

// PublicNames is every name this port is reached at: those routes select
// for it, then its own.
func (m *Model) PublicNames(instance, port string) []string {
	instance = m.siteOwner(instance, port)
	names := m.routePublicNames(instance, port)
	for _, name := range m.portNames(resolve.Hop{Instance: instance, Port: port}) {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// CertificateNames is the names an instance's own certificate is made for:
// every name one of its ports is reached at, sorted, or the instance's own
// name when it has none.
func (m *Model) CertificateNames(instance string) []string {
	var names []string
	if inst, _, ok := m.Resolved().Program(instance, resolve.SkipBroken); ok {
		for port := range inst.Ports {
			names = append(names, m.PublicNames(instance, port)...)
		}
	}
	if len(names) == 0 {
		return []string{inventory.LocalName(instance)}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// RoutesEntering reports the routes that enter this port.
func (m *Model) RoutesEntering(instance, port string) iter.Seq[string] {
	return func(yield func(string) bool) {
		hop := resolve.Hop{Instance: instance, Port: port}
		for _, entry := range m.routeEntrances[hop] {
			if entry.hop == hop && !yield(entry.route) {
				return
			}
		}
	}
}

// RouteDispatchAliases lists the other names a proxy can match on this hop.
func (m *Model) RouteDispatchAliases(route string, from, to resolve.Hop) []string {
	if !m.DispatchesByName(from.Instance) {
		return nil
	}
	entry, _ := m.g.Entry(route)
	names := m.portNames(to)
	if entry == from {
		names = m.RouteDNSNames(route)
	}
	primary := m.RouteNameAt(route, to)
	return slices.DeleteFunc(names, func(name string) bool { return name == primary })
}
