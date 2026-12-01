package derive

import (
	"fmt"
	"iter"

	"github.com/d0u9/rhumb/resolve"
)

// edgeAccess grants the caller on each edge of its kind (route-hop or
// route-origin) its account at the hop that authenticates it, unless the
// caller passes its own caller's identity.
type edgeAccess SourceKind

func (k edgeAccess) grantAccess(m *Model, _ accessInput) {
	for e := range m.Edges() {
		if source := m.EdgeSource(e); source.Kind == SourceKind(k) && !m.PassesIdentity(e.Source()) {
			m.grantRouteEdge(e, source)
		}
	}
}

// HopEdgesFrom yields the edges leaving instance's listening ports: what it
// forwards, as opposed to what it starts as an origin.
func (m *Model) HopEdgesFrom(instance string) iter.Seq[Edge] {
	return func(yield func(Edge) bool) {
		for e := range m.EdgesFrom(instance) {
			if m.EdgeSource(e).Kind == SourceRouteHop && !yield(e) {
				return
			}
		}
	}
}

func (m *Model) grantRouteEdge(e Edge, source Source) {
	hop := e.TerminalHop()
	if hop.Instance == "" {
		return
	}
	from, _, _ := m.g.Program(e.Source(), resolve.SkipBroken)
	manifest, _ := m.manifestOf(hop.Instance)
	m.grant(upstreamPrincipal(m.g, m, *from, manifest), hop.Instance, hop.Port, source)
}

// routeTerminals records where credentials land for each hop in a route:
// the nearest hop at or after it that does not pass its caller's identity,
// or the zero hop when the route ends before one.
func (m *Model) routeTerminals() map[string][]resolve.Hop {
	out := make(map[string][]resolve.Hop)
	for name := range m.g.Inventory().Routes {
		hops := m.g.Hops(name)
		terminals := make([]resolve.Hop, len(hops))
		var terminal resolve.Hop
		_, entry := m.g.Entry(name)
		for i := len(hops) - 1; i >= entry; i-- {
			if !m.PassesIdentity(hops[i].Instance) {
				terminal = hops[i]
			}
			terminals[i] = terminal
		}
		out[name] = terminals
	}
	return out
}

// deriveRouteIdentityErrors records each route whose last hop passes its
// caller's identity, so no hop of it authenticates the caller.
func (m *Model) deriveRouteIdentityErrors() {
	m.routeIdentityErrors = make(map[string]error)
	for name := range m.g.Inventory().Routes {
		hops := m.g.Hops(name)
		if entry, _ := m.g.Entry(name); entry.Instance == "" {
			continue
		}
		last := hops[len(hops)-1].Instance
		manifest, ok := m.manifestOf(last)
		switch {
		case !ok || !manifest.PassesIdentity():
		case manifest.Forwards:
			m.routeIdentityErrors[name] = fmt.Errorf("route %q ends on %q, which forwards: a relay terminates nothing, so the route needs a hop after it", name, last)
		default:
			m.routeIdentityErrors[name] = fmt.Errorf("route %q ends on %q, which passes its caller's identity: the route needs a hop that authenticates", name, last)
		}
	}
}

// RouteIdentityError reports a route that ends while still passing identity.
func (m *Model) RouteIdentityError(route string) error { return m.routeIdentityErrors[route] }
