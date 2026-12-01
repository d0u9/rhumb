package derive

import "github.com/d0u9/rhumb/resolve"

func (m *Model) accessFromHops() {
	for e := range m.Edges() {
		if e.FromInstance != "" || m.Forwards(e.Source()) {
			continue
		}
		from, _, _ := m.g.Program(e.Source(), resolve.SkipBroken)
		hop := e.TerminalHop()
		manifest, _ := m.manifestOf(hop.Instance)
		m.grant(upstreamPrincipal(m.g, m, *from, manifest), hop.Instance, hop.Port,
			Source{Kind: SourceRouteHop, Name: e.Route, From: e.Source()})
	}
}
