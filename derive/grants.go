package derive

import (
	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/inventory"
)

// UpstreamGrant is the grant edge's dialler holds at the hop it
// authenticates against (edge.Terminal, else edge.To), if any.
func (m *Model) UpstreamGrant(e *Edge) (Grant, bool) {
	if e == nil || e.upstreamGrant == nil {
		return Grant{}, false
	}
	return *e.upstreamGrant, true
}

// DialGrant is the grant instance holds, as itself, on the port hop dials.
func (m *Model) DialGrant(instance string, hop Hop) (Grant, bool) {
	for _, g := range m.Grants {
		if g.Instance == hop.Instance && g.Port == hop.Port && g.Principal.Kind == PrincipalInstance && g.Principal.ID == instance {
			return g, true
		}
	}
	return Grant{}, false
}

func (m *Model) bindUpstreamGrants(inv *inventory.Root, instances map[string]instanceRef, manifests map[string]confgen.Manifest) {
	exports := map[string]ExportInstance{}
	for _, ci := range m.ExportInstances {
		exports[ci.ID] = ci
	}
	for i := range m.Edges {
		e := &m.Edges[i]
		hop := e.Terminal
		if hop.Instance == "" {
			hop = e.To
		}
		to, ok := instances[hop.Instance]
		if !ok || !PortAuthenticates(manifests[to.inst.Service], m, hop.Instance, hop.Port) {
			continue
		}
		var principal Principal
		if e.FromInstance != "" {
			ci, ok := exports[e.FromInstance]
			if !ok {
				continue
			}
			owner := ci.User
			if ci.Node != "" {
				for _, n := range inv.Nodes {
					if n.ID == ci.Node && n.Broken == "" {
						owner = n.Owner
						break
					}
				}
			}
			user, ok := inv.Users[owner]
			if !ok {
				continue
			}
			principal = credentialPrincipal(user, owner, ci.Credential, manifests[to.inst.Service])
		} else {
			from, ok := instances[e.From.Instance]
			if !ok || forwards(e.From.Instance, instances, manifests) {
				continue
			}
			principal = upstreamPrincipal(inv, from.inst, manifests[to.inst.Service])
		}
		for j := range m.Grants {
			g := &m.Grants[j]
			if g.Instance == hop.Instance && g.Port == hop.Port && g.Principal.Kind == principal.Kind && g.Principal.ID == principal.ID {
				e.upstreamGrant = g
				break
			}
		}
	}
}
