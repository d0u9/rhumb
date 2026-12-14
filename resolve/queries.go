package resolve

import (
	"cmp"
	"iter"
	"slices"

	"github.com/d0u9/rhumb/inventory"
)

// AuthoredPrograms reports programs together with their containing node.
func (g *Graph) AuthoredPrograms(policy BrokenPolicy) iter.Seq2[inventory.Node, *inventory.Program] {
	return func(yield func(inventory.Node, *inventory.Program) bool) {
		for _, node := range g.inv.Nodes {
			if policy == SkipBroken && node.Broken != "" {
				continue
			}
			for program := range g.Programs(node) {
				if !yield(node, program) {
					return
				}
			}
		}
	}
}

// RoutesThrough reports each matching hop and its route name. An empty
// instance in the route does not refer to an authored process.
func (g *Graph) RoutesThrough(matches func(Hop) bool) iter.Seq2[string, Hop] {
	return func(yield func(string, Hop) bool) {
		for name := range g.inv.Routes {
			for _, hop := range g.Hops(name) {
				if hop.Instance != "" && matches(hop) && !yield(name, hop) {
					return
				}
			}
		}
	}
}

// RoutesUsingAny reports distinctly named routes touching any given instance.
func (g *Graph) RoutesUsingAny(instances map[string]bool) []string {
	var names []string
	seen := make(map[string]bool)
	for name := range g.RoutesThrough(func(hop Hop) bool { return instances[hop.Instance] }) {
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// ContainerUsed reports whether a program of a healthy node joins the network.
func (g *Graph) ContainerUsed(nodeID, network string) bool {
	if node, ok := g.Node(nodeID, SkipBroken); ok {
		for program := range g.Programs(node) {
			if _, joined := program.Containers[network]; joined {
				return true
			}
		}
	}
	return false
}

// Nodes returns all declarations in ID order, independent of workload.
func (g *Graph) Nodes() []inventory.Node {
	return slices.SortedFunc(slices.Values(g.inv.Nodes), func(a, b inventory.Node) int {
		return cmp.Compare(a.ID, b.ID)
	})
}
