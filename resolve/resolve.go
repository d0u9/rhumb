// Package resolve checks authored references between the inventory and derive
// stages. It indexes instances and parses hop, link and dial references.
package resolve

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/diag"
	"github.com/d0u9/rhumb/inventory"
)

// BrokenPolicy decides whether a lookup can return an instance on a broken node.
type BrokenPolicy int

const (
	SkipBroken BrokenPolicy = iota
	IncludeBroken
)

func referenceProblem(format string, args ...any) diag.Problem {
	return diag.Problem{Message: fmt.Sprintf(format, args...), Kind: diag.Reference}
}

// Hop names a port or, at the start of a route, its portless origin.
type Hop struct {
	Instance string
	Port     string
}

// ParseHop splits "<node>/<instance>:<port>" into instance ID and port.
func ParseHop(s string) (Hop, error) { return parseHop(s, false) }

func parseHop(s string, allowOrigin bool) (Hop, error) {
	instance, port, ok := strings.Cut(s, ":")
	if allowOrigin && !ok {
		node, local, qualified := strings.Cut(instance, inventory.QualifiedSep)
		if qualified && node != "" && local != "" && !strings.Contains(local, inventory.QualifiedSep) {
			return Hop{Instance: instance}, nil
		}
	}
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

type route struct {
	origin string
	name   string
	scopes []Scope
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
	ingress                 map[string]Ingress
	inv                     *inventory.Root
	instances               map[string]recordEntry[inventory.Instance]
	overrides               map[string]recordEntry[inventory.Override]
	processes               map[string]recordEntry[Process]
	nodeProcesses           map[string][]Process
	nodes                   map[string]nodeEntry
	routes                  map[string]route
	origins                 map[string][]string
	links                   map[string]link
	dials                   map[dialKey]dial
	indexError              error
	problems                []diag.Problem
	routeProblems           int
	hostProblems            []diag.Problem
	containerRouters        map[containerRouterKey]ContainerRouter
	containerRouterProblems map[string][]diag.Problem
}

type nodeEntry struct{ first, healthy *inventory.Node }

// Resolve indexes authored and normalized inventory records and checks their
// references. Address selection is the responsibility of derive.
func Resolve(inv *inventory.Root) *Graph {
	g := &Graph{
		inv: inv, nodes: map[string]nodeEntry{},
		instances: map[string]recordEntry[inventory.Instance]{},
		overrides: map[string]recordEntry[inventory.Override]{},
		processes: map[string]recordEntry[Process]{}, nodeProcesses: map[string][]Process{},
		routes: map[string]route{}, links: map[string]link{},
		dials: map[dialKey]dial{},
	}
	g.indexInstances()
	g.resolveIngress()
	g.origins = make(map[string][]string)
	var problems []diag.Problem
	hops := map[string][]string{}
	References(inv, "Route.Hops", func(r Ref) { hops[r.ownerID] = append(hops[r.ownerID], r.Value) })
	for _, name := range slices.Sorted(maps.Keys(inv.Routes)) {
		problems = g.resolveRoute(name, hops[name], problems)
	}
	problems = append(problems, g.originAccessProblems()...)
	problems = g.resolveRouteSelections(problems)

	g.routeProblems = len(problems)
	from, to := map[string]string{}, map[string]string{}
	References(inv, "Link.From", func(r Ref) { from[r.ownerID] = r.Value })
	References(inv, "Link.To", func(r Ref) { to[r.ownerID] = r.Value })
	for _, name := range slices.Sorted(maps.Keys(inv.Links)) {
		l, issues := g.resolveLink(name, from[name], to[name])
		l.firstProblem = len(problems)
		problems = append(problems, issues...)
		l.endProblem = len(problems)
		g.links[name] = l
	}
	References(inv, "Program.Dials", func(r Ref) {
		result, issue := g.resolveDial(r.ownerID, r.key, r.Value)
		if issue.Message != "" {
			problems = append(problems, issue)
			result.problem = len(problems)
		}
		g.dials[dialKey{r.ownerID, r.key}] = result
	})
	g.problems = problems
	g.hostProblems = hostProblems(inv)
	g.resolveContainerRouters()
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
		procs := processesOf(*node)
		if _, done := g.nodeProcesses[node.ID]; !done && node.Broken == "" {
			g.nodeProcesses[node.ID] = procs
		}
		for i := range procs {
			item := &procs[i]
			note(item.ID, node)
			indexRecord(g.processes, item.ID, recordRef[Process]{item, node, i})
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
func (g *Graph) Process(id string, policy BrokenPolicy) (*Process, inventory.Node, bool) {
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

// PortSelf is the own secrets an instance's, process's or override's port
// hands to everything granted on it, in the order it writes them; nil when
// it hands out none or names nothing that runs.
func (g *Graph) PortSelf(id, port string) []string {
	if p, _, ok := g.Program(id, SkipBroken); ok {
		return p.Ports[port].Self
	}
	if o, _, ok := g.Override(id, SkipBroken); ok {
		return o.Ports[port].Self
	}
	return nil
}

// Program is the running service id names: an authored instance, or a
// process that names a service. These are the two kinds a hop, a link end
// or a dial may name.
func (g *Graph) Program(id string, policy BrokenPolicy) (*inventory.Program, inventory.Node, bool) {
	if inst, node, ok := g.Instance(id, policy); ok {
		return &inst.Program, node, true
	}
	if proc, node, ok := g.Process(id, policy); ok && proc.HasService() {
		return &proc.Program, node, true
	}
	return nil, inventory.Node{}, false
}

// ValueProvider resolves a portless instance reference using route-origin syntax.
func (g *Graph) ValueProvider(raw string) (*inventory.Program, inventory.Node, error) {
	hop, err := parseHop(raw, true)
	if err != nil || hop.Port != "" {
		return nil, inventory.Node{}, fmt.Errorf("upstream %q: want <node>/<instance>", raw)
	}
	p, node, ok := g.Program(hop.Instance, SkipBroken)
	if !ok {
		return nil, inventory.Node{}, fmt.Errorf("upstream instance %q does not exist", raw)
	}
	return p, node, nil
}

func (g *Graph) programPorts(id string) (inventory.Ports, bool) {
	if p, _, ok := g.Program(id, SkipBroken); ok {
		return p.Ports, true
	}
	return nil, false
}

// Hops returns the route's checked references in authored order. A malformed
// element has a zero Hop so its neighbors keep their original positions.
func (g *Graph) Hops(name string) []Hop { return g.routes[name].hops }

// LastHop is the final destination, independent of credential handling.
func (g *Graph) LastHop(name string) Hop {
	hops := g.Hops(name)
	if len(hops) == 0 {
		return Hop{}
	}
	return hops[len(hops)-1]
}

// Origin returns the instance that starts a route without listening on a port.
func (g *Graph) Origin(route string) (string, bool) {
	id := g.routes[route].origin
	return id, id != ""
}

// StartsRoute reports whether the instance originates any portless route.
func (g *Graph) StartsRoute(instance string) bool { return len(g.origins[instance]) > 0 }

// OriginRoutes is every route the instance originates, in name order.
func (g *Graph) OriginRoutes(instance string) []string {
	return slices.Sorted(slices.Values(g.origins[instance]))
}

// Entry returns the first listening hop in a route and its authored index.
func (g *Graph) Entry(route string) (Hop, int) {
	hops := g.Hops(route)
	i := 0
	if _, ok := g.Origin(route); ok {
		i = 1
	}
	if i >= len(hops) {
		return Hop{}, i
	}
	return hops[i], i
}

// RouteError reports syntax errors before a route is evaluated.
func (g *Graph) RouteError(name string) error { return g.routes[name].syntax }

// EdgeError reports the reference error that prevents deriving this edge.
func (g *Graph) EdgeError(name string, index int) error { return g.routes[name].edges[index] }

// RouteProblems is the route diagnostics, every route's.
func (g *Graph) RouteProblems() []diag.Problem { return g.problems[:g.routeProblems] }

// HostProblems is every node whose host names no declared host.
func (g *Graph) HostProblems() []diag.Problem { return g.hostProblems }

// LinkEnds returns the parsed link endpoints when the link syntax is valid.
func (g *Graph) LinkEnds(name string) (string, Hop, bool) {
	l, ok := g.links[name]
	return l.from, l.to, ok && l.syntax == nil
}

// LinkPorts is every port some link's to names, whatever the rest of the
// inventory makes of the link.
func (g *Graph) LinkPorts() map[Hop]bool {
	out := map[Hop]bool{}
	for _, name := range slices.Sorted(maps.Keys(g.links)) {
		if _, to, ok := g.runningLink(name); ok {
			out[to] = true
		}
	}
	return out
}

// LinkPeers is, for each instance ending a link, the links it ends by the
// node their other end runs on, in link-name order.
func (g *Graph) LinkPeers() map[string]map[string][]string {
	out := map[string]map[string][]string{}
	add := func(instance, node, link string) {
		if out[instance] == nil {
			out[instance] = map[string][]string{}
		}
		out[instance][node] = append(out[instance][node], link)
	}
	for _, name := range slices.Sorted(maps.Keys(g.links)) {
		from, to, ok := g.runningLink(name)
		if !ok {
			continue
		}
		_, fromNode, _ := g.Program(from, SkipBroken)
		_, toNode, _ := g.Program(to.Instance, SkipBroken)
		add(from, toNode.ID, name)
		add(to.Instance, fromNode.ID, name)
	}
	return out
}

// runningLink is a link's ends when both parse and name programs that run.
func (g *Graph) runningLink(name string) (string, Hop, bool) {
	from, to, ok := g.LinkEnds(name)
	if !ok {
		return "", Hop{}, false
	}
	_, _, okFrom := g.Program(from, SkipBroken)
	_, _, okTo := g.Program(to.Instance, SkipBroken)
	return from, to, okFrom && okTo
}

// LinkError reports a bad link reference that prevents derivation.
func (g *Graph) LinkError(name string) error { return g.links[name].loadError }

// LinkProblems are the authored endpoint diagnostics for one link.
func (g *Graph) LinkProblems(name string) []diag.Problem {
	l := g.links[name]
	return g.problems[l.firstProblem:l.endProblem]
}

// Dial returns the hop when its instance and port can be used in derivation.
func (g *Graph) Dial(instance, name string) (Hop, bool) {
	d := g.dials[dialKey{instance, name}]
	return d.hop, d.exists
}

// DialProblem reports a dial reference validation failure before addressing.
func (g *Graph) DialProblem(instance, name string) diag.Problem {
	if index := g.dials[dialKey{instance, name}].problem; index != 0 {
		return g.problems[index-1]
	}
	return diag.Problem{}
}

// FirstDialProblem returns the first invalid authored dial in name order.
func (g *Graph) FirstDialProblem(instance string) diag.Problem {
	program, _, ok := g.Program(instance, IncludeBroken)
	if !ok {
		return diag.Problem{}
	}
	for _, name := range slices.Sorted(maps.Keys(program.Dials)) {
		if problem := g.DialProblem(instance, name); problem.Message != "" {
			return problem
		}
	}
	return diag.Problem{}
}

func (g *Graph) resolveRoute(name string, rawHops []string, problems []diag.Problem) []diag.Problem {
	r := route{hops: make([]Hop, len(rawHops))}
	seen := map[string]bool{}
	for i, raw := range rawHops {
		var hop Hop
		var err error
		if i == 0 && !strings.Contains(raw, ":") {
			hop, err = parseHop(raw, true)
			if err == nil {
				r.origin = hop.Instance
				g.origins[r.origin] = append(g.origins[r.origin], name)
			}
		} else {
			hop, err = ParseHop(raw)
		}
		r.hops[i] = hop
		if err != nil {
			if r.syntax == nil {
				r.syntax = fmt.Errorf("derive: route %q: %w", name, err)
			}
			problems = append(problems, referenceProblem("route %q: %s", name, err))
			continue
		}
		if seen[hop.Instance] {
			problems = append(problems, referenceProblem("route %q names instance %q twice", name, hop.Instance))
		}
		seen[hop.Instance] = true
		ports, ok := g.programPorts(hop.Instance)
		if !ok {
			problems = append(problems, referenceProblem("route %q: hop %q names an instance that does not exist", name, raw))
		} else if _, ok := ports[hop.Port]; !ok && !(i == 0 && r.origin != "") {
			problems = append(problems, referenceProblem("route %q: hop %q: instance %q has no port %q", name, raw, hop.Instance, hop.Port))
		}
	}
	if r.origin != "" && len(r.hops) == 1 {
		problems = append(problems, referenceProblem("route %q: origin %q needs a listening hop after it", name, r.origin))
	}
	if r.syntax == nil {
		for i := 0; i+1 < len(r.hops); i++ {
			r.edges = append(r.edges, g.edgeError(name, r.hops[i], r.hops[i+1]))
		}
	}
	g.routes[name] = r
	return problems
}

func (g *Graph) originAccessProblems() []diag.Problem {
	var problems []diag.Problem
	for _, user := range slices.Sorted(maps.Keys(g.inv.Users)) {
		for _, route := range g.inv.Users[user].Access {
			if origin, ok := g.Origin(route); ok {
				problems = append(problems, referenceProblem("user %q: route %q belongs to origin %q and cannot be granted to users", user, route, origin))
			}
		}
	}
	return problems
}

func (g *Graph) edgeError(name string, from, to Hop) error {
	if _, ok := g.programPorts(from.Instance); !ok {
		return fmt.Errorf("derive: route %q: hop %q: no such instance", name, from.Instance)
	}
	ports, ok := g.programPorts(to.Instance)
	if !ok {
		return fmt.Errorf("derive: route %q: hop %q: no such instance", name, to.Instance)
	}
	if _, ok := ports[to.Port]; !ok {
		return fmt.Errorf("derive: route %q: %s has no port %q", name, to.Instance, to.Port)
	}
	return nil
}

func (g *Graph) resolveLink(name, from, toRaw string) (link, []diag.Problem) {
	var problems []diag.Problem
	hop, err := ParseHop(toRaw)
	l := link{from: from, to: hop, syntax: err}
	_, fromExists := g.programPorts(l.from)
	to, toExists := g.programPorts(hop.Instance)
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

	if !fromExists {
		problems = append(problems, referenceProblem("link %q: from %q is not an authored instance", name, l.from))
	}
	if err != nil {
		problems = append(problems, referenceProblem("link %q: %s", name, err))
		return l, problems
	}
	if !toExists {
		problems = append(problems, referenceProblem("link %q: to %q is not an authored instance", name, hop.Instance))
	} else if _, ok := to[hop.Port]; !ok {
		problems = append(problems, referenceProblem("link %q: %s has no port %q", name, hop.Instance, hop.Port))
	}
	return l, problems
}

func (g *Graph) resolveDial(instance, name, raw string) (dial, diag.Problem) {
	hop, err := ParseHop(raw)
	if err != nil {
		return dial{}, referenceProblem("instance %q dials %q as %q, which is not [<node>/]<instance>:<port>", instance, name, raw)
	}
	d := dial{hop: hop}
	var problem diag.Problem
	to, ok := g.programPorts(hop.Instance)
	_, d.exists = to[hop.Port]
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
