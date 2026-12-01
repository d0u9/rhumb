package derive

import (
	"cmp"
	"iter"
	"slices"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

// Principal is the user whose credential an authored instance carries
// upstream, written or derived; false when it dials as itself.
func (m *Model) Principal(instance string) (string, bool) {
	user, ok := m.principals[instance]
	return user, ok
}

// Dials is every dial an instance makes, the ones it writes and the ones
// its service declares, resolved to the hop each reaches.
func (m *Model) Dials(instance string) map[string]resolve.Hop { return m.dials[instance] }

// Edges is every edge, for a view that lists them all.
func (m *Model) Edges() iter.Seq[Edge] { return slices.Values(m.edges) }

// ExportInstances is every export instance, for a view that lists them all.
func (m *Model) ExportInstances() iter.Seq[ExportInstance] { return slices.Values(m.exportInstances) }

// Links is links.yaml resolved, in name order.
func (m *Model) Links() iter.Seq[Link] { return slices.Values(m.links) }

// LinkMappings is every mapping riding a link, in link then key order.
func (m *Model) LinkMappings() iter.Seq[LinkMapping] { return slices.Values(m.linkMappings) }

// Grants is every grant, one per (principal, instance, port).
func (m *Model) Grants() iter.Seq[Grant] { return slices.Values(m.grants) }

// ExportInstance is the export instance with this ID.
func (m *Model) ExportInstance(id string) (ExportInstance, bool) {
	i := slices.IndexFunc(m.exportInstances, func(ci ExportInstance) bool { return ci.ID == id })
	if i < 0 {
		return ExportInstance{}, false
	}
	return m.exportInstances[i], true
}

// EdgesFrom is every edge instance starts, an authored hop or an export
// instance, in model order.
func (m *Model) EdgesFrom(instance string) iter.Seq[Edge] {
	return func(yield func(Edge) bool) {
		for _, e := range m.edges {
			if e.Source() == instance && !yield(e) {
				return
			}
		}
	}
}

// EdgeOn is the edge from starts on route.
func (m *Model) EdgeOn(route, from string) (Edge, bool) {
	i := slices.IndexFunc(m.edges, func(e Edge) bool { return e.Route == route && e.Source() == from })
	if i < 0 {
		return Edge{}, false
	}
	return m.edges[i], true
}

// EdgesInto is every edge whose To is instance, in model order.
func (m *Model) EdgesInto(instance string) iter.Seq[Edge] {
	return func(yield func(Edge) bool) {
		for _, e := range m.edges {
			if e.To.Instance == instance && !yield(e) {
				return
			}
		}
	}
}

// ExportInstanceFor is the export instance route derives for user, or,
// with no user, for node.
func (m *Model) ExportInstanceFor(route, user, node string) (ExportInstance, bool) {
	var found ExportInstance
	ok := false
	for _, ci := range m.exportInstances {
		if slices.Contains(ci.Routes, route) && (user != "" && ci.User == user || node != "" && ci.Node == node) {
			found, ok = ci, true
		}
	}
	return found, ok
}

// LinksOf is every link instance ends, from or to, in name order.
func (m *Model) LinksOf(instance string) iter.Seq[Link] {
	return func(yield func(Link) bool) {
		for _, l := range m.links {
			if (l.From == instance || l.To.Instance == instance) && !yield(l) {
				return
			}
		}
	}
}

// LinkMappingsOn is every mapping riding link, in key order.
func (m *Model) LinkMappingsOn(link string) iter.Seq[LinkMapping] {
	return func(yield func(LinkMapping) bool) {
		for _, mp := range m.linkMappings {
			if mp.Link == link && !yield(mp) {
				return
			}
		}
	}
}

// Source is the instance that starts the edge: the authored hop it leaves,
// or the export instance it leaves when it has no hop.
func (e Edge) Source() string { return cmp.Or(e.FromInstance, e.From.Instance) }

// manifestOf is the manifest of the service instance runs.
func (m *Model) manifestOf(instance string) (confgen.Manifest, bool) {
	p, _, ok := m.g.Program(instance, resolve.SkipBroken)
	if !ok {
		return confgen.Manifest{}, false
	}
	manifest, ok := m.manifests[p.Service]
	return manifest, ok
}

// Forwards reports whether instance's service moves bytes through without
// terminating them. It is read from the service, so an instance does not
// become a relay by accident of where it sits in a route.
func (m *Model) Forwards(instance string) bool {
	manifest, _ := m.manifestOf(instance)
	return manifest.Forwards
}

// FansOut reports whether instance's service declares that one instance is
// the entrance for several routes.
func (m *Model) FansOut(instance string) bool {
	manifest, _ := m.manifestOf(instance)
	return manifest.FansOut()
}

// DispatchesBy is how instance, when it fans out, tells its routes apart.
func (m *Model) DispatchesBy(instance string) string {
	manifest, _ := m.manifestOf(instance)
	return manifest.DispatchesBy()
}

// DispatchesByName reports whether instance is a proxy telling its routes
// apart by name.
func (m *Model) DispatchesByName(instance string) bool {
	manifest, _ := m.manifestOf(instance)
	return manifest.DispatchesByName()
}

// ServiceDialProblems is every dial a service declares that an instance
// neither writes nor resolves, sorted.
func (m *Model) ServiceDialProblems() []string { return m.serviceDialProblems }

// Names is every network's name table, in name order, and the conflicts.
// See names.
func (m *Model) Names() (map[string][]Name, []string) { return names(m.g, m.DispatchesByName) }

// ContainerNames is the name tables of each container network on node, and
// the conflicts. See containerNames.
func (m *Model) ContainerNames(node string) (map[string][]Name, []string) {
	return containerNames(m.g, node, m.DispatchesByName)
}

// Reservations is network's explicit interface reservations, in address
// order. See reservations.
func (m *Model) Reservations(network string) []Reservation {
	return reservations(m.g.Inventory(), network)
}

// ResolveAddress is the address from dials to at, by the rule an edge
// follows. See programAddress.
func (m *Model) ResolveAddress(from inventory.Program, fromNode inventory.Node, to inventory.Program, toNode inventory.Node) (address, network string, err error) {
	return programAddress(m.g.Inventory(), from, fromNode, to, toNode)
}

// Empty is a model of g holding no derived facts, for checking what needs
// none, as validate's tests do of roots that do not derive.
func Empty(g *resolve.Graph, manifests map[string]confgen.Manifest) *Model {
	return &Model{g: g, manifests: manifests}
}

// TerminalHop is the hop the edge's source authenticates against: Terminal
// when To forwards, To otherwise.
func (e Edge) TerminalHop() resolve.Hop {
	if e.Terminal.Instance == "" {
		return e.To
	}
	return e.Terminal
}
