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

type recordRef[T any] struct {
	value *T
	node  *inventory.Node
	pos   int
}

type recordEntry[T any] struct {
	first, healthy recordRef[T]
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
	instances     map[string]recordEntry[inventory.Instance]
	overrides     map[string]recordEntry[inventory.Override]
	processes     map[string]recordEntry[inventory.Process]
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
		inv: inv, nodes: map[string]nodeEntry{},
		instances: map[string]recordEntry[inventory.Instance]{},
		overrides: map[string]recordEntry[inventory.Override]{},
		processes: map[string]recordEntry[inventory.Process]{},
		hops:      map[string]parsedHop{}, routes: map[string]route{}, links: map[string]link{},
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
			problems = g.resolveDials(inst.ID, inst.Dials, problems)
		}
		for _, override := range node.Overrides {
			problems = g.resolveDials(override.ID, override.Unpinnable.Dials, problems)
		}
	}
	g.problems = problems
	return g
}

func (g *Graph) indexInstances() {
	seen := map[string]bool{}
	note := func(id string, node *inventory.Node) {
		if node.Broken == "" {
			if seen[id] && g.indexError == nil {
				g.indexError = fmt.Errorf("derive: instance %q is defined more than once", id)
			}
			seen[id] = true
		}
	}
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

		for i := range node.Instances {
			item := &node.Instances[i]
			note(item.ID, node)
			indexRecord(g.instances, item.ID, recordRef[inventory.Instance]{item, node, i})
		}
		for i := range node.Overrides {
			item := &node.Overrides[i]
			note(item.ID, node)
			indexRecord(g.overrides, item.ID, recordRef[inventory.Override]{item, node, i})
		}
		for i := range node.Processes {
			item := &node.Processes[i]
			note(item.ID, node)
			indexRecord(g.processes, item.ID, recordRef[inventory.Process]{item, node, i})
		}
	}
}

func indexRecord[T any](index map[string]recordEntry[T], id string, ref recordRef[T]) {
	entry := index[id]
	if entry.first.value == nil {
		entry.first = ref
	}
	if ref.node.Broken == "" && entry.healthy.value == nil {
		entry.healthy = ref
	}
	index[id] = entry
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

func (e recordEntry[T]) ref(policy BrokenPolicy) recordRef[T] {
	if policy == IncludeBroken {
		return e.first
	}
	return e.healthy
}

func recordResult[T any](ref recordRef[T]) (*T, inventory.Node, bool) {
	if ref.value == nil {
		return nil, inventory.Node{}, false
	}
	return ref.value, *ref.node, true
}

// Instance looks up an authored instance.
func (g *Graph) Instance(id string, policy BrokenPolicy) (*inventory.Instance, inventory.Node, bool) {
	return recordResult(g.instances[id].ref(policy))
}

// Override looks up an override of a derived export.
func (g *Graph) Override(id string, policy BrokenPolicy) (*inventory.Override, inventory.Node, bool) {
	return recordResult(g.overrides[id].ref(policy))
}

// Process looks up a declared process.
func (g *Graph) Process(id string, policy BrokenPolicy) (*inventory.Process, inventory.Node, bool) {
	return recordResult(g.processes[id].ref(policy))
}

// InstancePosition locates an authored instance in the node's instance slice.
func (g *Graph) InstancePosition(id string, policy BrokenPolicy) (string, int, bool) {
	ref := g.instances[id].ref(policy)
	if ref.value == nil {
		return "", 0, false
	}
	return ref.node.ID, ref.pos, true
}

// programPorts accepts the two inventory kinds that provide a service.
func (g *Graph) programPorts(id string) (inventory.Ports, bool) {
	if i, _, ok := g.Instance(id, SkipBroken); ok {
		return i.Ports, true
	}
	if p, _, ok := g.Process(id, SkipBroken); ok && p.HasService() {
		return p.Ports, true
	}
	return nil, false
}

// referencePorts preserves the derive-time check for referenced IDs,
// including entries validation will later reject as service endpoints.
func (g *Graph) referencePorts(id string) (inventory.Ports, bool) {
	if i, _, ok := g.Instance(id, SkipBroken); ok {
		return i.Ports, true
	}
	if o, _, ok := g.Override(id, SkipBroken); ok {
		return o.Ports, true
	}
	if p, _, ok := g.Process(id, SkipBroken); ok {
		return p.Ports, true
	}
	return nil, false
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
		ports, ok := g.programPorts(hop.Instance)
		if !ok {
			problems = append(problems, Problem{fmt.Sprintf("route %q: hop %q names an instance that does not exist", name, raw)})
		} else if _, ok := ports[hop.Port]; !ok {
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
	if _, ok := g.referencePorts(from.Instance); !ok {
		return fmt.Errorf("derive: route %q: hop %q: no such instance", name, from.Instance)
	}
	ports, ok := g.referencePorts(to.Instance)
	if !ok {
		return fmt.Errorf("derive: route %q: hop %q: no such instance", name, to.Instance)
	}
	if _, ok := ports[to.Port]; !ok {
		return fmt.Errorf("derive: route %q: %s has no port %q", name, to.Instance, to.Port)
	}
	return nil
}

func (g *Graph) resolveLink(name string, authored inventory.Link) (link, []Problem) {
	var problems []Problem
	hop, err := g.parse(authored.To)
	l := link{from: authored.From, to: hop, syntax: err}
	_, fromExists := g.referencePorts(l.from)
	to, toExists := g.referencePorts(hop.Instance)
	switch {
	case !fromExists:
		l.loadError = fmt.Errorf("derive: link %q: from %q: no such instance", name, l.from)
	case err != nil:
		l.loadError = fmt.Errorf("derive: link %q: %w", name, err)
	case !toExists:
		l.loadError = fmt.Errorf("derive: link %q: to %q: no such instance", name, hop.Instance)
	default:
		if _, ok := to[hop.Port]; !ok {
			l.loadError = fmt.Errorf("derive: link %q: %s has no port %q", name, hop.Instance, hop.Port)
		}
	}

	if _, ok := g.programPorts(l.from); !ok {
		problems = append(problems, Problem{fmt.Sprintf("link %q: from %q is not an authored instance", name, l.from)})
	}
	if err != nil {
		problems = append(problems, Problem{fmt.Sprintf("link %q: %s", name, err)})
		return l, problems
	}
	to, ok := g.programPorts(hop.Instance)
	if !ok {
		problems = append(problems, Problem{fmt.Sprintf("link %q: to %q is not an authored instance", name, hop.Instance)})
	} else if _, ok := to[hop.Port]; !ok {
		problems = append(problems, Problem{fmt.Sprintf("link %q: %s has no port %q", name, hop.Instance, hop.Port)})
	}
	return l, problems
}

func (g *Graph) resolveDials(instance string, dials map[string]string, problems []Problem) []Problem {
	for _, name := range slices.Sorted(maps.Keys(dials)) {
		result, issue := g.resolveDial(instance, name, dials[name])
		if issue.Message != "" {
			problems = append(problems, issue)
			result.problem = len(problems)
		}
		g.dials[dialKey{instance, name}] = result
	}
	return problems
}

func (g *Graph) resolveDial(instance, name, raw string) (dial, Problem) {
	hop, err := g.parse(raw)
	if err != nil {
		return dial{}, Problem{fmt.Sprintf("instance %q dials %q as %q, which is not [<node>/]<instance>:<port>", instance, name, raw)}
	}
	d := dial{hop: hop}
	var problem Problem
	if to, ok := g.referencePorts(hop.Instance); ok {
		_, d.exists = to[hop.Port]
	}
	to, ok := g.programPorts(hop.Instance)
	switch {
	case !ok:
		problem.Message = fmt.Sprintf("instance %q dials %q at instance %q, which does not exist", instance, name, hop.Instance)
	case hop.Instance == instance:
		problem.Message = fmt.Sprintf("instance %q dials itself as %q", instance, name)
	default:
		if _, ok := to[hop.Port]; !ok {
			problem.Message = fmt.Sprintf("instance %q dials %q at %s, and %q has no port %q", instance, name, raw, hop.Instance, hop.Port)
		}
	}
	return d, problem
}
