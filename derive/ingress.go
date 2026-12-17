package derive

import (
	"cmp"
	"fmt"
	"iter"
	"maps"
	"net/netip"
	"slices"

	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

type ingressIndex struct {
	active map[string]Entrance
	owners map[resolve.Hop]string
	edges  map[string]map[string]Edge
	scopes map[string]map[string][]resolve.Scope
	routes map[string]map[string]bool
}

type localBinding struct{ node, original string }

func (m *Model) proxySource(id string) string { return cmp.Or(m.g.Ingress(id).Source, id) }
func (m *Model) siteOwner(id, port string) string {
	return cmp.Or(m.ingress.owners[resolve.Hop{Instance: id, Port: port}], id)
}

// SharedRoutes includes unbound sites because they still render a response.
func (m *Model) SharedRoutes(id string) iter.Seq[string] {
	return slices.Values(slices.Sorted(maps.Keys(m.ingress.routes[id])))
}
func (m *Model) addSharedRoute(id, route string) {
	if m.ingress.routes[id] == nil {
		m.ingress.routes[id] = map[string]bool{}
	}
	m.ingress.routes[id][route] = true
}

func (m *Model) dnsEntrance(at Entrance) Entrance {
	if active, ok := m.ingress.active[at.Hop.Instance]; ok {
		at.Node = active.Node
		at.Hop.Instance = active.Hop.Instance
	}
	return at
}

// A shared entry moves its own names and the names it serves for a backend.
func (m *Model) sharedSite(e routeEntrance, hop resolve.Hop) bool {
	if _, ok := m.ingress.active[e.hop.Instance]; !ok {
		return true
	}
	return hop == e.hop || hop == m.routeDNSPort(e.route)
}

func (m *Model) entryScopes(id, route string) []resolve.Scope {
	scopes, ok := m.ingress.scopes[id][route]
	if !ok {
		return m.g.RouteSourceScopes(route)
	}
	out := slices.Clone(scopes)
	for j := range out {
		out[j].Subnets = slices.Clone(out[j].Subnets)
	}
	return out
}

func (m *Model) indexIngress() error {
	m.ingress = ingressIndex{
		active: map[string]Entrance{},
		owners: map[resolve.Hop]string{},
		edges:  map[string]map[string]Edge{},
		scopes: map[string]map[string][]resolve.Scope{},
		routes: map[string]map[string]bool{},
	}
	bindings := map[localBinding]*inventory.Program{}
	for n, p := range m.g.AuthoredPrograms(resolve.SkipBroken) {
		i := m.g.Ingress(p.ID)
		if i.BackendFor != "" {
			key := localBinding{n.ID, i.BackendFor}
			if bindings[key] != nil {
				return fmt.Errorf("%s: duplicate binding for %s", n.ID, i.BackendFor)
			}
			bindings[key] = p
		}
		if i.Active == "" {
			continue
		}
		active, node, _ := m.g.Instance(i.Active, resolve.SkipBroken)
		if i.Source != "" || !m.DispatchesByName(p.ID) || (active.ID != p.ID && m.g.Ingress(active.ID).Source != p.ID) {
			return fmt.Errorf("%s: invalid active_ingress %q", p.ID, i.Active)
		}
		if ip, err := netip.ParseAddr(active.Bind); err == nil && ip.IsLoopback() {
			return fmt.Errorf("%s: active ingress %s binds only to loopback", p.ID, active.ID)
		}
		if len(node.Networks) == 0 {
			return fmt.Errorf("%s: active ingress has no network endpoint", p.ID)
		}
		m.ingress.active[p.ID] = Entrance{Node: node.ID, Hop: resolve.Hop{Instance: active.ID}}
	}
	if err := m.checkDNSOwners(); err != nil {
		return err
	}
	used := map[localBinding]bool{}
	for n, p := range m.g.AuthoredPrograms(resolve.SkipBroken) {
		if m.g.Ingress(p.ID).Source == "" {
			continue
		}
		if err := m.bindIngress(n, p, bindings, used); err != nil {
			return err
		}
	}
	for key, b := range bindings {
		if !used[key] {
			return fmt.Errorf("%s: no local ingress uses backend_for %q", b.ID, key.original)
		}
	}
	return nil
}

func (m *Model) checkDNSOwners() error {
	if len(m.ingress.active) == 0 {
		return nil
	}
	for hop, entries := range m.routeEntrances {
		var owner string
		for _, e := range entries {
			if !m.DispatchesByName(e.hop.Instance) || !m.sharedSite(e, hop) {
				continue
			}
			if owner != "" && owner != e.hop.Instance && (m.g.Ingress(owner).Active != "" || m.g.Ingress(e.hop.Instance).Active != "") && len(m.portNames(hop)) > 0 {
				return fmt.Errorf("%s:%s has ambiguous ingress owners %s and %s", hop.Instance, hop.Port, owner, e.hop.Instance)
			}
			owner = e.hop.Instance
		}
	}
	return nil
}

func (m *Model) bindIngress(n inventory.Node, member *inventory.Program, bindings map[localBinding]*inventory.Program, used map[localBinding]bool) error {
	source, _, _ := m.g.Instance(m.proxySource(member.ID), resolve.SkipBroken)
	if m.g.Ingress(source.ID).Active == "" || !m.DispatchesByName(member.ID) || m.PassesIdentity(source.ID) != m.PassesIdentity(member.ID) {
		return fmt.Errorf("%s: incompatible ingress_source %q", member.ID, source.ID)
	}
	for range m.HopEdgesFrom(member.ID) {
		return fmt.Errorf("%s: shared ingress cannot also declare forwarding routes", member.ID)
	}
	for name, p := range member.Ports {
		if p.Published != "" || len(p.Names) > 0 {
			return fmt.Errorf("%s: publish %q on ingress source only", member.ID, name)
		}
	}
	m.ingress.edges[member.ID] = map[string]Edge{}
	m.ingress.scopes[member.ID] = map[string][]resolve.Scope{}
	for name, p := range source.Ports {
		routes := slices.Collect(m.RoutesEntering(source.ID, name))
		if len(routes) == 0 && p.Published == "" && len(p.Names) == 0 {
			continue
		}
		port, ok := member.Ports[name]
		if !ok || port.Number != p.Number || port.ProtocolOr() != p.ProtocolOr() || m.PortAuthenticates(member.ID, name) || m.PortAuthenticates(source.ID, name) {
			return fmt.Errorf("%s: incompatible ingress port %q", member.ID, name)
		}
		for range m.RoutesEntering(member.ID, name) {
			return fmt.Errorf("%s: cannot override shared port %q", member.ID, name)
		}
		m.ingress.owners[resolve.Hop{Instance: member.ID, Port: name}] = source.ID
		for _, route := range routes {
			if err := m.bindScopes(member, n, route); err != nil {
				return err
			}
			m.addSharedRoute(member.ID, route)
		}
	}
	for e := range m.HopEdgesFrom(source.ID) {
		if _, ok := m.ingress.scopes[member.ID][e.Route]; !ok || e.Link != "" {
			return fmt.Errorf("%s: unsupported indirect ingress %s", member.ID, e.Route)
		}
		key := localBinding{n.ID, e.To.Instance}
		edge, err := m.bindEdge(member, n, e, bindings[key])
		if err != nil {
			return err
		}
		m.ingress.edges[member.ID][e.Route] = edge
		if edge.To.Instance != "" {
			used[key] = true
			m.addSharedRoute(edge.To.Instance, e.Route)
			if m.ingress.scopes[edge.To.Instance] == nil {
				m.ingress.scopes[edge.To.Instance] = map[string][]resolve.Scope{}
			}
			m.ingress.scopes[edge.To.Instance][e.Route] = m.ingress.scopes[member.ID][e.Route]
			m.edges = append(m.edges, edge)
		}
	}
	return nil
}

func (m *Model) bindScopes(member *inventory.Program, n inventory.Node, route string) error {
	scopes := m.g.RouteSourceScopes(route)
	for j, s := range scopes {
		local := m.g.LocalScope(s, n)
		_, joined := member.Containers[s.Name]
		_, on := n.Networks[s.Name]
		if local.Kind != s.Kind || s.Kind == resolve.ContainerScope && !joined || s.Kind == resolve.NetworkScope && !on {
			return fmt.Errorf("%s: missing scope %q for %s", member.ID, s.Name, route)
		}
		scopes[j] = local
	}
	m.ingress.scopes[member.ID][route] = scopes
	return nil
}

func (m *Model) bindEdge(member *inventory.Program, n inventory.Node, e Edge, target *inventory.Program) (Edge, error) {
	out := Edge{Route: e.Route, From: resolve.Hop{Instance: member.ID, Port: e.From.Port}}
	if target == nil {
		return out, nil
	}
	if m.g.LastHop(e.Route) != e.To {
		return out, fmt.Errorf("%s: cannot truncate route %q after %s", member.ID, e.Route, e.To.Instance)
	}
	port, ok := target.Ports[e.To.Port]
	orig, _, _ := m.portOwner(e.To.Instance)
	if !ok || port.ProtocolOr() != orig[e.To.Port].ProtocolOr() {
		return out, fmt.Errorf("%s: incompatible backend port %q", target.ID, e.To.Port)
	}
	if m.g.Ingress(target.ID).Source != "" || m.g.Ingress(target.ID).Active != "" || m.PassesIdentity(target.ID) || e.Terminal != e.To {
		return out, fmt.Errorf("%s: shared backend must terminate route %q", target.ID, e.Route)
	}
	auth := m.PortAuthenticates(target.ID, e.To.Port)
	if m.PortAuthenticates(e.To.Instance, e.To.Port) != auth {
		return out, fmt.Errorf("%s: incompatible backend authentication for %s", target.ID, e.To.Instance)
	}
	if auth && m.PassesIdentity(member.ID) {
		return out, fmt.Errorf("%s: cannot project caller credentials onto %s", member.ID, target.ID)
	}
	out.To = resolve.Hop{Instance: target.ID, Port: e.To.Port}
	out.Terminal = out.To
	out.Port = port.Number
	var err error
	out.Address, out.Network, out.Container, err = resolveEndpoint(*member, n, *target, n, nil, "")
	if err != nil {
		return out, err
	}
	if port.Published == "" && len(port.Names) == 0 {
		m.ingress.owners[out.To] = e.To.Instance
	}
	return out, nil
}
