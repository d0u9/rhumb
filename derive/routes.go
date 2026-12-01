package derive

import (
	"fmt"

	"github.com/d0u9/rhumb/resolve"
)

func (m *Model) accessFromHops() {
	for e := range m.Edges() {
		if e.FromInstance != "" || m.PassesIdentity(e.Source()) {
			continue
		}
		from, _, _ := m.g.Program(e.Source(), resolve.SkipBroken)
		hop := e.TerminalHop()
		if hop.Instance == "" {
			continue
		}
		manifest, _ := m.manifestOf(hop.Instance)
		m.grant(upstreamPrincipal(m.g, m, *from, manifest), hop.Instance, hop.Port,
			Source{Kind: SourceRouteHop, Name: e.Route, From: e.Source()})
	}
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
		for i := len(hops) - 1; i >= 0; i-- {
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
		if len(hops) == 0 {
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
