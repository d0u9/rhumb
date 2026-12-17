package derive

import (
	"maps"
	"net/netip"
	"slices"

	"github.com/d0u9/rhumb/resolve"
)

// ProxyOptions returns the service defaults overridden by the target port.
func (m *Model) ProxyOptions(hop resolve.Hop) map[string]any {
	options := map[string]any{}
	manifest, _ := m.ManifestOf(hop.Instance)
	maps.Copy(options, manifest.Proxy)
	ports, _, _ := m.portOwner(hop.Instance)
	maps.Copy(options, ports[hop.Port].Proxy)
	return options
}

// OverlappingIngress identifies the entrance where two routes can match
// the same client. A member's local subnets may differ from the source's.
func (m *Model) OverlappingIngress(source, first, second string) string {
	if scopeSetsOverlap(m.g.RouteSourceScopes(first), m.g.RouteSourceScopes(second)) {
		return source
	}
	for _, id := range slices.Sorted(maps.Keys(m.ingress.scopes)) {
		if m.proxySource(id) == source && scopeSetsOverlap(m.ingress.scopes[id][first], m.ingress.scopes[id][second]) {
			return id
		}
	}
	return ""
}

func scopeSetsOverlap(first, second []resolve.Scope) bool {
	for _, a := range first {
		for _, b := range second {
			if scopesOverlap(a, b) {
				return true
			}
		}
	}
	return false
}

// scopesOverlap reports whether one client can be in both scopes. A node's
// loopback is that node's alone, whatever prefix another node's shares.
func scopesOverlap(a, b resolve.Scope) bool {
	switch {
	case a.Name == b.Name || a.Kind == resolve.Unscoped || b.Kind == resolve.Unscoped:
		return true
	case a.Kind == resolve.NodeScope || b.Kind == resolve.NodeScope:
		return false
	}
	for _, p := range scopePrefixes(a) {
		for _, q := range scopePrefixes(b) {
			if p.Overlaps(q) {
				return true
			}
		}
	}
	return false
}

func scopePrefixes(scope resolve.Scope) []netip.Prefix {
	var out []netip.Prefix
	for _, subnet := range scope.Subnets {
		if prefix, err := netip.ParsePrefix(subnet); err == nil {
			out = append(out, prefix)
		}
	}
	return out
}

// ProxyDownstream is a forwarding rule and the clients it accepts.
type ProxyDownstream struct {
	Edge
	Scopes           []resolve.Scope
	SiteFrom, SiteTo resolve.Hop
}

// ProxyDownstreams combines repeated explicit selections of the same
// site and destination. The first route names the combined rule.
func (m *Model) ProxyDownstreams(instance string) []ProxyDownstream {

	type selection struct {
		from, to            resolve.Hop
		name, address, link string
		port                int
	}
	var rules []ProxyDownstream
	index := map[selection]int{}
	for edge := range m.HopEdgesFrom(m.proxySource(instance)) {
		original := edge
		if projected, ok := m.ingress.edges[instance][edge.Route]; ok {
			edge = projected
		}
		scopes := m.entryScopes(instance, edge.Route)
		entry, _ := m.g.Entry(edge.Route)
		name := m.g.RouteName(edge.Route)
		if name != "" && original.From == entry && m.DispatchesByName(instance) {
			key := selection{edge.From, original.To, name, edge.Address, edge.Link, edge.Port}
			if i, found := index[key]; found {
				rules[i].Scopes = unionRouteScopes(rules[i].Scopes, scopes)
				continue
			}
			index[key] = len(rules)
		}
		rules = append(rules, ProxyDownstream{Edge: edge, Scopes: scopes, SiteFrom: original.From, SiteTo: original.To})
	}
	return rules
}

func unionRouteScopes(first, second []resolve.Scope) []resolve.Scope {
	for _, scope := range second {
		if !slices.ContainsFunc(first, func(existing resolve.Scope) bool { return existing.Name == scope.Name }) {
			first = append(first, scope)
		}
	}
	return first
}
