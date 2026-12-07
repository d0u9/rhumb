package derive

import (
	"fmt"
	"iter"
	"maps"
	"slices"

	"github.com/d0u9/rhumb/resolve"
)

// edgeAccess grants the caller on each edge of its kind (route-hop or
// route-origin) its account at the hop that authenticates it, unless the
// caller passes its own caller's identity.
type edgeAccess SourceKind

func (k edgeAccess) grantAccess(m *Model, _ accessInput) {
	for e := range m.Edges() {
		if source := m.EdgeSource(e); source.Kind == SourceKind(k) && !m.PassesIdentityOn(e) {
			m.grantRouteEdge(e, source)
		}
	}
}

// PassesIdentityOn reports whether this edge forwards a caller's identity.
func (m *Model) PassesIdentityOn(e Edge) bool {
	return m.EdgeSource(e).Kind != SourceRouteOrigin && m.PassesIdentity(e.Source())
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
	hop := e.Terminal
	if hop.Instance == "" {
		return
	}
	from, _, _ := m.g.Program(e.Source(), resolve.SkipBroken)
	manifest, _ := m.ManifestOf(hop.Instance)
	principal := upstreamPrincipal(m.g, m, *from, manifest)
	if principal.Kind == PrincipalUser && !slices.Contains(m.g.Inventory().Users[principal.Group].CredentialNames(), principal.Slot) {
		return
	}
	m.grant(principal, hop.Instance, hop.Port, source)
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
// caller's identity, so no hop of it authenticates the caller. A route to a
// proxy's own site that no credential opens has no caller to authenticate.
func (m *Model) deriveRouteIdentityErrors() {
	m.routeIdentityErrors = make(map[string]error)
	for name := range m.g.Inventory().Routes {
		hops := m.g.Hops(name)
		if entry, _ := m.g.Entry(name); entry.Instance == "" {
			continue
		}
		last := hops[len(hops)-1].Instance
		manifest, ok := m.ManifestOf(last)
		switch {
		case !ok || !manifest.PassesIdentity():
		case manifest.Forwards:
			m.routeIdentityErrors[name] = fmt.Errorf("route %q ends on %q, which forwards: a relay terminates nothing, so the route needs a hop after it", name, last)
		case m.g.RouteEndsAtOwnName(name) && !m.g.Inventory().RouteOpened(name):
		default:
			m.routeIdentityErrors[name] = fmt.Errorf("route %q ends on %q, which passes its caller's identity: the route needs a hop that authenticates", name, last)
		}
	}
}

// RouteIdentityError reports a route that ends while still passing identity.
func (m *Model) RouteIdentityError(route string) error { return m.routeIdentityErrors[route] }

// Successor is one step of a route as written: a listening hop and the hop
// after it.
type Successor struct {
	Route    string
	From, To resolve.Hop
}

// Successors is every step of every route, in route then hop order, read
// from the resolved hops. It needs no derivation, so a model of a root
// that does not derive answers it too.
func (m *Model) Successors() []Successor {
	var out []Successor
	for _, route := range slices.Sorted(maps.Keys(m.g.Inventory().Routes)) {
		hops := m.g.Hops(route)
		_, entry := m.g.Entry(route)
		for i := entry; i+1 < len(hops); i++ {
			if hops[i].Instance != "" && hops[i+1].Instance != "" {
				out = append(out, Successor{Route: route, From: hops[i], To: hops[i+1]})
			}
		}
	}
	return out
}

// ExportServices is, for each user and each device, the services whose
// exports its files can be written in: for every route it opens, the
// service its credential ends at, as deriveExports writes them. A model of
// a root that does not derive answers it too.
func (m *Model) ExportServices() map[string]map[string]bool {
	inv := m.g.Inventory()
	terminals := m.routeTerminals()
	out := map[string]map[string]bool{}
	reach := func(who, service string) {
		if out[who] == nil {
			out[who] = map[string]bool{}
		}
		out[who][service] = true
	}
	for _, key := range slices.Sorted(maps.Keys(inv.Users)) {
		user := inv.Users[key]
		for _, route := range user.Access {
			if _, origin := m.g.Origin(route); origin {
				continue
			}
			_, entry := m.g.Entry(route)
			if entry >= len(terminals[route]) {
				continue
			}
			to, _, ok := m.g.Program(terminals[route][entry].Instance, resolve.SkipBroken)
			if !ok {
				continue
			}
			// A credential narrowed to fewer routes does not reach what
			// those other routes enter, and neither does the device
			// carrying it.
			if slices.ContainsFunc(user.CredentialNames(), func(c string) bool { return user.OpensRoute(c, route) }) {
				reach(key, to.Service)
			}
			for _, n := range inv.Nodes {
				if n.Broken == "" && n.Owner == key && user.OpensRoute(n.CredentialOr(), route) {
					reach(n.ID, to.Service)
				}
			}
		}
	}
	return out
}
