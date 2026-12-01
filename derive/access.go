package derive

import (
	"cmp"
	"iter"
	"slices"

	"github.com/d0u9/rhumb/resolve"
)

// Source identifies the route, link or dial that gives a principal access.
type Source struct {
	Kind SourceKind
	Name string
	// From is the instance that dials on this source's behalf: the
	// originating hop for route-hop, link and dial, the export instance for
	// route-user, empty for a route-user credential no export carries.
	From string
}

// SourceKind is the set of declarations that can give a principal access.
type SourceKind string

// Access source kinds.
const (
	SourceRouteUser SourceKind = "route-user"
	SourceRouteHop  SourceKind = "route-hop"
	SourceLink      SourceKind = "link"
	SourceDial      SourceKind = "dial"
)

type accessKey struct {
	kind               PrincipalKind
	id, instance, port string
}

func (m *Model) grant(p Principal, instance, port string, source Source) {
	key := accessKey{p.Kind, p.ID, instance, port}
	if i, ok := m.accessIndex[key]; ok {
		a := &m.accesses[i]
		at, found := slices.BinarySearchFunc(a.Sources, source, func(a, b Source) int {
			return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Name, b.Name), cmp.Compare(a.From, b.From))
		})
		if !found {
			a.Sources = slices.Insert(a.Sources, at, source)
		}
		return
	}
	m.accessIndex[key] = len(m.accesses)
	m.accesses = append(m.accesses, Access{Principal: p, Instance: instance, Port: port, Sources: []Source{source}})
}

// Accesses yields one record per principal and port.
func (m *Model) Accesses() iter.Seq[Access] { return slices.Values(m.accesses) }

// Access yields the ports accessible to p.
func (m *Model) Access(p Principal) iter.Seq[Access] {
	return func(yield func(Access) bool) {
		for a := range m.Accesses() {
			if a.Principal.Kind == p.Kind && a.Principal.ID == p.ID && !yield(a) {
				return
			}
		}
	}
}

// UpstreamAccess returns the credential an edge uses at its terminal hop.
func (m *Model) UpstreamAccess(e Edge) (Access, bool) {
	hop := e.TerminalHop()
	to, _, ok := m.g.Program(hop.Instance, resolve.SkipBroken)
	if !ok || !PortAuthenticates(m.manifests[to.Service], m, hop.Instance, hop.Port) {
		return Access{}, false
	}
	kind := SourceRouteHop
	if e.FromInstance != "" {
		kind = SourceRouteUser
	}
	source := Source{Kind: kind, Name: e.Route, From: e.Source()}
	for a := range m.Accesses() {
		if a.Instance == hop.Instance && a.Port == hop.Port && slices.Contains(a.Sources, source) {
			return a, true
		}
	}
	return Access{}, false
}

// DialAccess returns the credential an instance holds as itself on hop.
func (m *Model) DialAccess(instance string, hop resolve.Hop) (Access, bool) {
	for a := range m.Access(instancePrincipal(instance)) {
		if a.Instance == hop.Instance && a.Port == hop.Port {
			return a, true
		}
	}
	return Access{}, false
}
