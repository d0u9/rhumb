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

// LoopbackTargets is every port program dials at its own node's loopback, on a
// route or by a dial, its members' included: each once, in order.
func (m *Model) LoopbackTargets(program string) []resolve.Hop {
	runs := func(instance string) bool {
		runner, _, ok := m.g.Runner(instance, resolve.SkipBroken)
		return ok && runner.ID == program
	}
	var out []resolve.Hop
	for _, e := range m.edges {
		if e.Address == PublishLoopback && runs(e.DialerOr()) {
			out = append(out, e.To)
		}
	}
	for instance, hops := range m.dials {
		if !runs(instance) {
			continue
		}
		from, fromNode, _ := m.g.Program(instance, resolve.SkipBroken)
		for _, hop := range hops {
			to, toNode, ok := m.g.Program(hop.Instance, resolve.SkipBroken)
			if !ok {
				continue
			}
			if address, _, err := m.ResolveAddress(*from, fromNode, *to, toNode); err == nil && address == PublishLoopback {
				out = append(out, hop)
			}
		}
	}
	slices.SortFunc(out, func(a, b resolve.Hop) int {
		return cmp.Or(cmp.Compare(a.Instance, b.Instance), cmp.Compare(a.Port, b.Port))
	})
	return slices.Compact(out)
}

// serviceDial is the one instance of decl.Service a caller dials when it
// names none: the candidates in the innermost scope the two share — one
// container network, then one node, then each network in preference order the
// caller reaches — and exactly one of them. None anywhere, or two in the first
// scope holding any, is an error saying which to write.
func serviceDial(g *resolve.Graph, from inventory.Program, fromNode inventory.Node, decl confgen.DialDecl) (string, error) {
	inv := g.Inventory()
	type candidate struct {
		inst inventory.Program
		node inventory.Node
	}
	var all []candidate
	for _, n := range g.Inventory().Nodes {
		if n.Broken != "" {
			continue
		}
		for inst := range g.Programs(n) {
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
// that cannot be resolved is left out and reported in the second result,
// sorted.
func deriveDials(g *resolve.Graph, manifests map[string]confgen.Manifest) (map[string]map[string]resolve.Hop, []string) {
	inv := g.Inventory()
	out := map[string]map[string]resolve.Hop{}
	var problems []string
	add := func(id, name string, hop resolve.Hop) {
		if out[id] == nil {
			out[id] = map[string]resolve.Hop{}
		}
		out[id][name] = hop
	}
	for _, n := range inv.Nodes {
		if n.Broken != "" {
			continue
		}
		for inst := range g.Programs(n) {
			for name := range inst.Dials {
				if hop, ok := g.Dial(inst.ID, name); ok {
					add(inst.ID, name, hop)
				}
			}
			for name, decl := range manifests[inst.Service].Dials {
				if _, ok := inst.Dials[name]; ok {
					continue
				}
				target, err := serviceDial(g, *inst, n, decl)
				if err != nil {
					problems = append(problems, fmt.Sprintf("instance %q dials %q by service: %s", inst.ID, name, err))
					continue
				}
				if hop, err := resolve.ParseHop(target); err == nil {
					add(inst.ID, name, hop)
				}
			}
		}
	}
	slices.Sort(problems)
	return out, problems
}

// dialAccess gives every instance dialling a port that authenticates per
// principal its own account there: the instance itself, as a link's from
// and an upstream instance with no principal already are. A dial into a
// port that authenticates nobody grants nothing, nor does one its service
// declares with credential none, whichever form names its target. A dial
// is still no edge:
// this is the whole of what it adds. See
// docs/inventory.md#dialling-a-port-that-authenticates.
type dialAccess struct{}

func (dialAccess) grantAccess(m *Model, _ accessInput) {
	g := m.g
	var programs []*inventory.Program
	for _, n := range g.Inventory().Nodes {
		if n.Broken == "" {
			programs = slices.AppendSeq(programs, g.Programs(n))
		}
	}
	slices.SortFunc(programs, func(a, b *inventory.Program) int { return cmp.Compare(a.ID, b.ID) })
	for _, from := range programs {
		dials := m.Dials(from.ID)
		manifest, _ := m.ManifestOf(from.ID)
		for _, name := range slices.Sorted(maps.Keys(dials)) {
			hop := dials[name]
			if !m.PortAuthenticates(hop.Instance, hop.Port) || !manifest.Dials[name].CarriesCredential() {
				continue
			}
			m.grant(InstancePrincipal(m.g, from.ID), hop.Instance, hop.Port,
				Source{Kind: SourceDial, Name: name, From: from.ID})
		}
	}
}
