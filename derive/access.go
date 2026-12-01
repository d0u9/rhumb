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
	SourceRouteUser   SourceKind = "route-user"
	SourceRouteOrigin SourceKind = "route-origin"
	SourceRouteHop    SourceKind = "route-hop"
	SourceLink        SourceKind = "link"
	SourceDial        SourceKind = "dial"
)

// accessSource is one way of authoring access. Each kind is one
// implementation, in the file that derives what it grants from, and one
// line in accessSources; every implementation grants through Model.grant.
type accessSource interface {
	grantAccess(m *Model, in accessInput)
}

// accessInput is what derivation has computed by the time access is granted
// and the model does not keep.
type accessInput struct {
	users []userRoute
}

// accessSources is every kind of access source, in the order Accesses
// lists what they grant.
var accessSources = []accessSource{linkAccess{}, userAccess{}, edgeAccess(SourceRouteHop), edgeAccess(SourceRouteOrigin), dialAccess{}}

func (m *Model) deriveAccess(in accessInput) {
	for _, source := range accessSources {
		source.grantAccess(m, in)
	}
}

func (m *Model) grant(p Principal, instance, port string, source Source) {
	// ponytail: linear scan per grant, O(n²) over accesses; index them again
	// if a root reaches thousands.
	if i := slices.IndexFunc(m.accesses, func(a Access) bool {
		return a.Principal.Kind == p.Kind && a.Principal.ID == p.ID && a.Instance == instance && a.Port == port
	}); i >= 0 {
		a := &m.accesses[i]
		at, found := slices.BinarySearchFunc(a.Sources, source, func(a, b Source) int {
			return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Name, b.Name), cmp.Compare(a.From, b.From))
		})
		if !found {
			a.Sources = slices.Insert(a.Sources, at, source)
		}
		return
	}
	m.accesses = append(m.accesses, Access{Principal: p, Instance: instance, Port: port, Sources: []Source{source}})
}

// Accesses yields one record per principal and port.
func (m *Model) Accesses() iter.Seq[Access] { return slices.Values(m.accesses) }

// EdgeSource is the access source an edge's caller authenticates through:
// route-user from an export instance, route-origin from a route's portless
// origin, route-hop from a listening hop. It is the one place an edge's kind
// is decided.
func (m *Model) EdgeSource(e Edge) Source {
	kind := SourceRouteHop
	if e.FromInstance != "" {
		kind = SourceRouteUser
	} else if origin, ok := m.g.Origin(e.Route); ok && e.From == (resolve.Hop{Instance: origin}) {
		kind = SourceRouteOrigin
	}
	return Source{Kind: kind, Name: e.Route, From: e.Source()}
}

// AccessFor is the access source gives at hop, when hop's port
// authenticates per principal.
func (m *Model) AccessFor(source Source, hop resolve.Hop) (Access, bool) {
	to, _, ok := m.g.Program(hop.Instance, resolve.SkipBroken)
	if !ok || !PortAuthenticates(m.manifests[to.Service], m, hop.Instance, hop.Port) {
		return Access{}, false
	}
	for a := range m.Accesses() {
		if a.Instance == hop.Instance && a.Port == hop.Port && slices.Contains(a.Sources, source) {
			return a, true
		}
	}
	return Access{}, false
}

// UpstreamAccess returns the credential an edge uses at its terminal hop.
func (m *Model) UpstreamAccess(e Edge) (Access, bool) {
	return m.AccessFor(m.EdgeSource(e), e.TerminalHop())
}

// LinkAccess returns the credential a link's from end uses at its to end.
func (m *Model) LinkAccess(l Link) (Access, bool) {
	return m.AccessFor(Source{Kind: SourceLink, Name: l.Name, From: l.From}, l.To)
}

// DialAccess returns the credential instance holds through its dial name
// on hop.
func (m *Model) DialAccess(instance, name string, hop resolve.Hop) (Access, bool) {
	return m.AccessFor(Source{Kind: SourceDial, Name: name, From: instance}, hop)
}
