package derive

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

// ServiceDial is the one instance of decl.Service a caller dials when it
// names none: the candidates in the innermost scope the two share — one
// container network, then one node, then each network in preference order the
// caller reaches — and exactly one of them. None anywhere, or two in the first
// scope holding any, is an error saying which to write.
func ServiceDial(inv *inventory.Root, from inventory.Program, fromNode inventory.Node, decl confgen.DialDecl) (string, error) {
	type candidate struct {
		inst inventory.Program
		node inventory.Node
	}
	var all []candidate
	for _, n := range inv.Nodes {
		if n.Broken != "" {
			continue
		}
		for inst := range n.Programs() {
			if inst.Service != decl.Service || inst.ID == from.ID {
				continue
			}
			if _, ok := inst.Ports[decl.Port]; ok {
				all = append(all, candidate{*inst, n})
			}
		}
	}
	levels := []struct {
		name string
		in   func(c candidate) bool
	}{
		{"container network", func(c candidate) bool {
			return c.node.ID == fromNode.ID && fromNode.SharedContainer(from, c.inst) != ""
		}},
		{"node " + fromNode.ID, func(c candidate) bool { return c.node.ID == fromNode.ID }},
	}
	for _, network := range networkOrder(inv) {
		network := network
		levels = append(levels, struct {
			name string
			in   func(c candidate) bool
		}{"network " + network, func(c candidate) bool {
			_, has := c.node.Networks[network]
			return has && reaches(fromNode, network, inv.Universal)
		}})
	}
	for _, level := range levels {
		var found []string
		for _, c := range all {
			if level.in(c) {
				found = append(found, c.inst.ID)
			}
		}
		switch len(found) {
		case 0:
			continue
		case 1:
			return found[0] + ":" + decl.Port, nil
		default:
			slices.Sort(found)
			return "", fmt.Errorf("%s instances %s share %s with it: write the dial", decl.Service, strings.Join(found, ", "), level.name)
		}
	}
	return "", fmt.Errorf("no %s instance with port %q shares a scope with it: write the dial, or add one", decl.Service, decl.Port)
}

// deriveDials is every instance's dials resolved to hops: what it writes,
// and each dial its service declares and it does not write. A declared dial
// that cannot be resolved is left out; ServiceDialIssues reports it.
func deriveDials(g *resolve.Graph, manifests map[string]confgen.Manifest) map[string]map[string]resolve.Hop {
	inv := g.Inventory()
	out := map[string]map[string]resolve.Hop{}
	add := func(id, name string, hop resolve.Hop) {
		if out[id] == nil {
			out[id] = map[string]resolve.Hop{}
		}
		out[id][name] = hop
	}
	written := func(id string, dials map[string]string) {
		for name := range dials {
			if hop, ok := g.Dial(id, name); ok {
				add(id, name, hop)
			}
		}
	}
	for _, n := range inv.Nodes {
		if n.Broken != "" {
			continue
		}
		for _, o := range n.Overrides {
			written(o.ID, o.Unpinnable.Dials)
		}
		for inst := range n.Programs() {
			written(inst.ID, inst.Dials)
			for name, decl := range manifests[inst.Service].Dials {
				if _, ok := inst.Dials[name]; ok {
					continue
				}
				target, err := ServiceDial(inv, *inst, n, decl)
				if err != nil {
					continue
				}
				if hop, err := resolve.ParseHop(target); err == nil {
					add(inst.ID, name, hop)
				}
			}
		}
	}
	return out
}

// ServiceDialIssues is every declared dial an instance neither writes nor
// resolves, sorted.
func ServiceDialIssues(inv *inventory.Root, manifests map[string]confgen.Manifest) []string {
	var out []string
	for _, n := range inv.Nodes {
		if n.Broken != "" {
			continue
		}
		for inst := range n.Programs() {
			for name, decl := range manifests[inst.Service].Dials {
				if _, ok := inst.Dials[name]; ok {
					continue
				}
				if _, err := ServiceDial(inv, *inst, n, decl); err != nil {
					out = append(out, fmt.Sprintf("instance %q dials %q by service: %s", inst.ID, name, err))
				}
			}
		}
	}
	slices.Sort(out)
	return out
}

// dialGrants gives every instance dialling a port that authenticates per
// principal its own account there: the instance itself, as a link's from
// and an upstream instance with no principal already are. A dial into a
// port that authenticates nobody grants nothing. A dial is still no edge:
// this is the whole of what it adds. See
// docs/inventory.md#dialling-a-port-that-authenticates.
func dialGrants(g *resolve.Graph, manifests map[string]confgen.Manifest, m *Model) {
	var programs []*inventory.Program
	for _, n := range g.Inventory().Nodes {
		if n.Broken == "" {
			programs = slices.AppendSeq(programs, n.Programs())
			for _, override := range n.Overrides {
				p := override.Pinned()
				programs = append(programs, &p)
			}
		}
	}
	slices.SortFunc(programs, func(a, b *inventory.Program) int { return cmp.Compare(a.ID, b.ID) })
	for _, from := range programs {
		dials := m.Dials(from.ID)
		for _, name := range slices.Sorted(maps.Keys(dials)) {
			hop := dials[name]
			to, _, _ := routeProgram(g, hop.Instance, resolve.SkipBroken)
			if !PortAuthenticates(manifests[to.Service], m, hop.Instance, hop.Port) {
				continue
			}
			flat := inventory.FlatID(from.ID)
			m.Grants = append(m.Grants, Grant{
				Principal: Principal{Kind: PrincipalInstance, ID: from.ID, Name: flat, Group: flat, Slot: inventory.DefaultCredential},
				Instance:  hop.Instance, Port: hop.Port,
			})
		}
	}
}
