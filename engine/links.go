package engine

import (
	"cmp"
	"slices"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/render"
	"github.com/d0u9/rhumb/resolve"
)

// linksFor is every link instance ends, in name order, as the render context
// gives them. See docs/links.md#the-render-context.
func (m Renderer) linksFor(instance string) ([]render.Link, error) {
	var out []render.Link
	for l := range m.Data.Derived.LinksOf(instance) {
		end := "to"
		if l.From == instance {
			end = "from"
		}
		peer, err := m.linkReach(l, end)
		if err != nil {
			return nil, err
		}
		out = append(out, render.Link{Name: l.Name, End: end, Peer: peer, Carries: m.carriesOf(l.Name)})
	}
	return out, nil
}

func (m Renderer) linkReach(l derive.Link, end string) (render.Reach, error) {
	account := inventory.FlatID(l.From)
	if end == "to" {
		return m.reach(reachSpec{hop: resolve.Hop{Instance: l.From}, account: account})
	}
	spec := reachSpec{
		hop: l.To, terminal: l.To, address: l.Address, number: l.Port, account: account,
		publish: l.Network != "" && l.Network == m.Data.Inv.Universal,
		context: "link " + l.Name, credentialContext: "link " + l.Name,
	}
	var toRole confgen.Manifest
	if to := m.programByID(l.To.Instance); to != nil {
		toRole = m.Data.Manifests[to.Service]
	}
	if derive.PortAuthenticates(toRole, m.Data.Derived, l.To.Instance, l.To.Port) {
		spec.credential = reachCredential(l.To, account, inventory.DefaultCredential)
	}
	if from := m.programByID(l.From); from != nil {
		if role := m.Data.Manifests[from.Service]; role.LinkFrom() {
			spec.wants = *role.Link.From
		}
	}
	return m.reach(spec)
}

// carriesOf is a link's mappings, the same at both ends, in key order.
func (m Renderer) carriesOf(link string) []render.LinkMapping {
	var out []render.LinkMapping
	for mp := range m.Data.Derived.LinkMappingsOn(link) {
		entrance := render.LinkEndpoint{Instance: inventory.LocalName(mp.Entrance.Instance), Port: mp.Entrance.Port}
		if inst := m.programByID(mp.Entrance.Instance); inst != nil {
			p := inst.Ports[mp.Entrance.Port]
			entrance.Number, entrance.Protocol = p.Number, p.ProtocolOr()
			if m.Data.Derived.DispatchesByName(mp.Entrance.Instance) {
				entrance.Published = m.Data.Derived.PublishedName(mp.Target.Instance, mp.Target.Port)
			}
		}
		target := render.LinkEndpoint{Instance: inventory.LocalName(mp.Target.Instance), Port: mp.Target.Port, Number: mp.Port, Address: mp.Address}
		if inst := m.programByID(mp.Target.Instance); inst != nil {
			target.Protocol = inst.Ports[mp.Target.Port].ProtocolOr()
		}
		routes := make([]string, len(mp.Routes))
		for i, r := range mp.Routes {
			routes[i] = inventory.FlatID(r)
		}
		out = append(out, render.LinkMapping{Key: mp.Key, Entrance: entrance, Target: target, Routes: routes})
	}
	slices.SortFunc(out, func(a, b render.LinkMapping) int { return cmp.Compare(a.Key, b.Key) })
	return out
}
