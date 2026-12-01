// Package resolve checks authored references between the inventory and derive
// stages. It indexes instances and parses hop, link and dial references.
package resolve

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/inventory"
)

// BrokenPolicy decides whether a lookup can return an instance on a broken node.
type BrokenPolicy int

const (
	SkipBroken BrokenPolicy = iota
	IncludeBroken
)

// Problem is an inventory diagnostic.
type Problem struct{ Message string }

// Hop names an instance and one of its ports.
type Hop struct {
	Instance string
	Port     string
}

// ParseHop splits "<node>/<instance>:<port>" into instance ID and port.
func ParseHop(s string) (Hop, error) {
	instance, port, ok := strings.Cut(s, ":")
	if !ok || instance == "" || port == "" {
		return Hop{}, fmt.Errorf("hop %q: want <node>/<instance>:<port>", s)
	}
	return Hop{Instance: instance, Port: port}, nil
}

type instanceRef struct {
	inst *inventory.Instance
	node *inventory.Node
	pos  int
}

type instanceEntry struct {
	first, healthy            instanceRef
	authored, healthyAuthored instanceRef
}

type parsedHop struct {
	hop Hop
	err error
}

type route struct {
	hops   []Hop
	syntax error
	edges  []error
}

type link struct {
	from                     string
	to                       Hop
	syntax                   error
	loadError                error
	firstProblem, endProblem int
}

type dialKey struct{ instance, name string }

type dial struct {
	hop     Hop
	exists  bool
	problem int
}

// Graph is the reference index for one inventory snapshot. It reports two
// different things about references. Problems are what validate reports:
// a reference to something that is not an authored instance or port. Fatal
// errors (IndexError, RouteError, EdgeError, LinkError) are what makes the
// graph impossible to derive at all: a reference to nothing, overrides
// included. They use different lookups and different wording on purpose.
type Graph struct {
	inv           *inventory.Root
	instances     map[string]instanceEntry
	nodes         map[string]nodeEntry
	hops          map[string]parsedHop
	routes        map[string]route
	links         map[string]link
	dials         map[dialKey]dial
	indexError    error
	problems      []Problem
	routeProblems int
}

type nodeEntry struct{ first, healthy *inventory.Node }

// Resolve indexes authored and normalized inventory records and checks their
// references. Address selection is the responsibility of derive.
func Resolve(inv *inventory.Root) *Graph {
	g := &Graph{
		inv: inv, instances: map[string]instanceEntry{}, nodes: map[string]nodeEntry{},
		hops: map[string]parsedHop{}, routes: map[string]route{}, links: map[string]link{},
		dials: map[dialKey]dial{},
	}
	g.indexInstances()
	var problems []Problem
	for _, name := range slices.Sorted(maps.Keys(inv.Routes)) {
		problems = g.resolveRoute(name, inv.Routes[name].Hops, problems)
	}
	g.routeProblems = len(problems)
	for _, name := range slices.Sorted(maps.Keys(inv.Links)) {
		l, issues := g.resolveLink(name, inv.Links[name])
		l.firstProblem = len(problems)
		problems = append(problems, issues...)
		l.endProblem = len(problems)
		g.links[name] = l
	}
	for _, node := range inv.Nodes {
		if node.Broken != "" {
			continue
		}
		for _, inst := range node.Instances {
			for _, name := range slices.Sorted(maps.Keys(inst.Dials)) {
				result, issue := g.resolveDial(inst.ID, name, inst.Dials[name])
				if issue.Message != "" {
					problems = append(problems, issue)
					result.problem = len(problems)
				}
				g.dials[dialKey{inst.ID, name}] = result
			}
		}
	}
	g.problems = problems
	return g
}

func (g *Graph) indexInstances() {
	for ni := range g.inv.Nodes {
		node := &g.inv.Nodes[ni]
		n := g.nodes[node.ID]
		if n.first == nil {
			n.first = node
		}
		if node.Broken == "" && n.healthy == nil {
			n.healthy = node
		}
		g.nodes[node.ID] = n
		for ii := range node.Instances {
			inst := &node.Instances[ii]
			ref := instanceRef{inst: inst, node: node, pos: ii}
			entry := g.instances[inst.ID]
			if entry.first.inst == nil {
				entry.first = ref
			}
			if inst.Service != "" && entry.authored.inst == nil {
				entry.authored = ref
			}
			if node.Broken == "" {
				if entry.healthy.inst == nil {
					entry.healthy = ref
				} else if g.indexError == nil {
					g.indexError = fmt.Errorf("derive: instance %q is defined more than once", inst.ID)
				}
				if inst.Service != "" && entry.healthyAuthored.inst == nil {
					entry.healthyAuthored = ref
				}
			}
			g.instances[inst.ID] = entry
		}
	}
}

// Problems is every reference diagnostic validate reports, in a stable order.
func (g *Graph) Problems() []Problem { return g.problems }

// Node returns the node with id.
func (g *Graph) Node(id string, policy BrokenPolicy) (inventory.Node, bool) {
	n := g.nodes[id].healthy
	if policy == IncludeBroken {
		n = g.nodes[id].first
	}
	if n == nil {
		return inventory.Node{}, false
	}
	return *n, true
}

// Inventory returns the indexed inventory for reading.
func (g *Graph) Inventory() *inventory.Root { return g.inv }

// IndexError reports the first duplicate on a non-broken node, which
// prevents deriving an unambiguous model.
func (g *Graph) IndexError() error { return g.indexError }

func instanceResult(ref instanceRef) (*inventory.Instance, inventory.Node, bool) {
	if ref.inst == nil {
		return nil, inventory.Node{}, false
	}
	return ref.inst, *ref.node, true
}

// Instance returns any instance matching id, including an override.
func (g *Graph) Instance(id string, policy BrokenPolicy) (*inventory.Instance, inventory.Node, bool) {
	entry := g.instances[id]
	if policy == IncludeBroken {
		return instanceResult(entry.first)
	}
	return instanceResult(entry.healthy)
}

// Authored returns an instance matching id with a declared service.
func (g *Graph) Authored(id string, policy BrokenPolicy) (*inventory.Instance, inventory.Node, bool) {
	entry := g.instances[id]
	if policy == IncludeBroken {
		return instanceResult(entry.authored)
	}
	return instanceResult(entry.healthyAuthored)
}

// AuthoredPosition returns the node and slice position used to locate
// the same authored instance in a migration's copy of the inventory.
func (g *Graph) AuthoredPosition(id string, policy BrokenPolicy) (string, int, bool) {
	ref := g.instances[id].healthyAuthored
	if policy == IncludeBroken {
		ref = g.instances[id].authored
	}
	if ref.inst == nil {
		return "", 0, false
	}
	return ref.node.ID, ref.pos, true
}

// InstanceIDs returns the indexed IDs in name order.
func (g *Graph) InstanceIDs(policy BrokenPolicy) []string {
	ids := slices.Sorted(maps.Keys(g.instances))
	if policy == IncludeBroken {
		return ids
	}
	return slices.DeleteFunc(ids, func(id string) bool { return g.instances[id].healthy.inst == nil })
}

func (g *Graph) parse(raw string) (Hop, error) {
	if p, ok := g.hops[raw]; ok {
		return p.hop, p.err
	}
	hop, err := ParseHop(raw)
	g.hops[raw] = parsedHop{hop, err}
	return hop, err
}

// Hop retrieves a parsed reference. Migration can also pass rewritten text
// that does not yet occur in this snapshot.
func (g *Graph) Hop(raw string) (Hop, error) {
	if p, ok := g.hops[raw]; ok {
		return p.hop, p.err
	}
	return ParseHop(raw)
}

// Hops returns the route's checked references in authored order. A malformed
// element has a zero Hop so its neighbors keep their original positions.
func (g *Graph) Hops(name string) []Hop { return g.routes[name].hops }

// RouteError reports syntax errors before a route is evaluated.
func (g *Graph) RouteError(name string) error { return g.routes[name].syntax }

// EdgeError reports the reference error that prevents deriving this edge.
func (g *Graph) EdgeError(name string, index int) error { return g.routes[name].edges[index] }

// RouteProblems is the route diagnostics, every route's.
func (g *Graph) RouteProblems() []Problem { return g.problems[:g.routeProblems] }

// LinkEnds returns the parsed link endpoints when the link syntax is valid.
func (g *Graph) LinkEnds(name string) (string, Hop, bool) {
	l, ok := g.links[name]
	return l.from, l.to, ok && l.syntax == nil
}

// LinkError reports a bad link reference that prevents derivation.
func (g *Graph) LinkError(name string) error { return g.links[name].loadError }

// LinkProblems are the authored endpoint diagnostics for one link.
func (g *Graph) LinkProblems(name string) []Problem {
	l := g.links[name]
	return g.problems[l.firstProblem:l.endProblem]
}

// Dial returns the hop when its instance and port can be used in derivation.
func (g *Graph) Dial(instance, name string) (Hop, bool) {
	d := g.dials[dialKey{instance, name}]
	return d.hop, d.exists
}

// DialProblem reports a dial reference validation failure before addressing.
func (g *Graph) DialProblem(instance, name string) Problem {
	if index := g.dials[dialKey{instance, name}].problem; index != 0 {
		return g.problems[index-1]
	}
	return Problem{}
}

func (g *Graph) resolveRoute(name string, rawHops []string, problems []Problem) []Problem {
	r := route{hops: make([]Hop, len(rawHops))}
	seen := map[string]bool{}
	for i, raw := range rawHops {
		hop, err := g.parse(raw)
		r.hops[i] = hop
		if err != nil {
			if r.syntax == nil {
				r.syntax = fmt.Errorf("derive: route %q: %w", name, err)
			}
			problems = append(problems, Problem{fmt.Sprintf("route %q: %s", name, err)})
			continue
		}
		if seen[hop.Instance] {
			problems = append(problems, Problem{fmt.Sprintf("route %q names instance %q twice", name, hop.Instance)})
		}
		seen[hop.Instance] = true
		inst, _, ok := g.Authored(hop.Instance, SkipBroken)
		if !ok {
			problems = append(problems, Problem{fmt.Sprintf("route %q: hop %q names an instance that does not exist", name, raw)})
		} else if _, ok := inst.Ports[hop.Port]; !ok {
			problems = append(problems, Problem{fmt.Sprintf("route %q: hop %q: instance %q has no port %q", name, raw, hop.Instance, hop.Port)})
		}
	}
	if r.syntax == nil {
		for i := 0; i+1 < len(r.hops); i++ {
			r.edges = append(r.edges, g.edgeError(name, r.hops[i], r.hops[i+1]))
		}
	}
	g.routes[name] = r
	return problems
}

func (g *Graph) edgeError(name string, from, to Hop) error {
	if _, _, ok := g.Instance(from.Instance, SkipBroken); !ok {
		return fmt.Errorf("derive: route %q: hop %q: no such instance", name, from.Instance)
	}
	inst, _, ok := g.Instance(to.Instance, SkipBroken)
	if !ok {
		return fmt.Errorf("derive: route %q: hop %q: no such instance", name, to.Instance)
	}
	if _, ok := inst.Ports[to.Port]; !ok {
		return fmt.Errorf("derive: route %q: %s has no port %q", name, to.Instance, to.Port)
	}
	return nil
}

func (g *Graph) resolveLink(name string, authored inventory.Link) (link, []Problem) {
	var problems []Problem
	hop, err := g.parse(authored.To)
	l := link{from: authored.From, to: hop, syntax: err}
	_, _, fromExists := g.Instance(l.from, SkipBroken)
	to, _, toExists := g.Instance(hop.Instance, SkipBroken)
	switch {
	case !fromExists:
		l.loadError = fmt.Errorf("derive: link %q: from %q: no such instance", name, l.from)
	case err != nil:
		l.loadError = fmt.Errorf("derive: link %q: %w", name, err)
	case !toExists:
		l.loadError = fmt.Errorf("derive: link %q: to %q: no such instance", name, hop.Instance)
	default:
		if _, ok := to.Ports[hop.Port]; !ok {
			l.loadError = fmt.Errorf("derive: link %q: %s has no port %q", name, hop.Instance, hop.Port)
		}
	}

	if _, _, ok := g.Authored(l.from, SkipBroken); !ok {
		problems = append(problems, Problem{fmt.Sprintf("link %q: from %q is not an authored instance", name, l.from)})
	}
	if err != nil {
		problems = append(problems, Problem{fmt.Sprintf("link %q: %s", name, err)})
		return l, problems
	}
	to, _, ok := g.Authored(hop.Instance, SkipBroken)
	if !ok {
		problems = append(problems, Problem{fmt.Sprintf("link %q: to %q is not an authored instance", name, hop.Instance)})
	} else if _, ok := to.Ports[hop.Port]; !ok {
		problems = append(problems, Problem{fmt.Sprintf("link %q: %s has no port %q", name, hop.Instance, hop.Port)})
	}
	return l, problems
}

func (g *Graph) resolveDial(instance, name, raw string) (dial, Problem) {
	hop, err := g.parse(raw)
	if err != nil {
		return dial{}, Problem{fmt.Sprintf("instance %q dials %q as %q, which is not [<node>/]<instance>:<port>", instance, name, raw)}
	}
	d := dial{hop: hop}
	var problem Problem
	if to, _, ok := g.Instance(hop.Instance, SkipBroken); ok {
		_, d.exists = to.Ports[hop.Port]
	}
	to, _, ok := g.Authored(hop.Instance, SkipBroken)
	switch {
	case !ok:
		problem.Message = fmt.Sprintf("instance %q dials %q at instance %q, which does not exist", instance, name, hop.Instance)
	case hop.Instance == instance:
		problem.Message = fmt.Sprintf("instance %q dials itself as %q", instance, name)
	default:
		if _, ok := to.Ports[hop.Port]; !ok {
			problem.Message = fmt.Sprintf("instance %q dials %q at %s, and %q has no port %q", instance, name, raw, hop.Instance, hop.Port)
		}
	}
	return d, problem
}
