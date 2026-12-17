package resolve

import (
	"fmt"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/diag"
	"github.com/d0u9/rhumb/inventory"
)

func (g *Graph) resolveRouteSelections(problems []diag.Problem) []diag.Problem {
	names := make(map[string][]string, len(g.routes))
	References(g.inv, "Route.Scope", func(r Ref) {
		names[r.Owner] = []string{r.Value}
	})
	References(g.inv, "Route.Also", func(r Ref) {
		if strings.TrimSpace(r.Value) == "" {
			problems = append(problems, referenceProblem("route %q: also requires a scope name", r.Owner))
			return
		}
		if names[r.Owner] == nil {
			names[r.Owner] = []string{""}
		}
		if !slices.Contains(names[r.Owner], r.Value) {
			names[r.Owner] = append(names[r.Owner], r.Value)
		}
	})
	for id := range g.routes {
		entry, _ := g.Entry(id)
		_, node, _ := g.Program(entry.Instance, SkipBroken)
		r := g.routes[id]
		if names[id] == nil {
			names[id] = []string{""}
		}
		for _, name := range names[id] {
			r.scopes = append(r.scopes, g.sourceScope(name, node))
		}
		g.routes[id] = r
	}
	References(g.inv, "Route.Name", func(r Ref) {
		entry, _ := g.Entry(r.Owner)
		ports, ok := g.programPorts(entry.Instance)
		if !ok {
			return
		}
		port, ok := ports[entry.Port]
		if !ok {
			return
		}
		if port.Published != r.Value && !slices.Contains(port.Names, r.Value) {
			problems = append(problems, referenceProblem("route %q: name %q is not published by entry %s:%s", r.Owner, r.Value, entry.Instance, entry.Port))
			return
		}
		selected := g.routes[r.Owner]
		selected.name = r.Value
		g.routes[r.Owner] = selected
	})
	return problems
}

// RouteName is the entrance name a route selects, empty when it selects none.
func (g *Graph) RouteName(route string) string { return g.routes[route].name }

// RouteEndsAtOwnName reports a route whose entry is its last hop and whose
// name selects one of the names that entry answers to itself: a proxy's own
// site, with no hop behind it.
func (g *Graph) RouteEndsAtOwnName(route string) bool {
	_, entry := g.Entry(route)
	return g.routes[route].name != "" && entry == len(g.Hops(route))-1
}

// ScopeKind identifies the object an ingress scope resolves to.
type ScopeKind uint8

const (
	UnknownScope ScopeKind = iota
	Unscoped
	NetworkScope
	NodeScope
	ContainerScope
)

// Scope describes the source CIDRs of a route scope.
type Scope struct {
	Name    string
	Subnets []string
	Kind    ScopeKind
}

// RoutePrimaryScope is the scope a route is written under: where its
// clients, and any credential opening it, come from. Scopes under also add
// ways in and nothing else.
func (g *Graph) RoutePrimaryScope(route string) Scope {
	if scopes := g.routes[route].scopes; len(scopes) > 0 {
		return scopes[0]
	}
	return Scope{Kind: Unscoped}
}

// RouteSourceScopes is every scope of a route, the primary first, then each
// one under also in the order written.
func (g *Graph) RouteSourceScopes(route string) []Scope {
	out := slices.Clone(g.routes[route].scopes)
	for i := range out {
		out[i].Subnets = slices.Clone(out[i].Subnets)
	}
	return out
}

func (g *Graph) sourceScope(name string, node inventory.Node) Scope {
	scope := Scope{Name: name}
	switch {
	case name == "":
		scope.Kind = Unscoped
	case name == g.inv.Universal || slices.Contains(g.inv.Networks, name):
		scope.Kind = NetworkScope
		if subnet := g.inv.Network(name).Subnet; subnet != "" {
			scope.Subnets = []string{subnet}
		}
	default:
		if _, ok := g.Node(name, IncludeBroken); ok {
			scope.Kind = NodeScope
			scope.Subnets = []string{"127.0.0.0/8", "::1/128"}
		} else if i := slices.IndexFunc(node.Containers, func(c inventory.ContainerNetwork) bool { return c.Name == name }); i >= 0 {
			scope.Kind = ContainerScope
			if subnet := node.Containers[i].Subnet; subnet != "" {
				scope.Subnets = []string{subnet}
			}
		}
	}
	return scope
}

// RenameContainerNetwork rewrites the node-local declaration and its
// references. It returns the route identities whose primary scope moves.
func RenameContainerNetwork(inv *inventory.Root, g *Graph, indexNode int, from, to string) ([]Change, []string, error) {
	n := &inv.Nodes[indexNode]
	if slices.Contains(n.ContainerNames(), to) {
		return nil, nil, fmt.Errorf("node %q already has container network %q", n.ID, to)
	}
	changes := Rename(inv, TargetContainerNetwork, map[string]string{inventory.QualifiedID(n.ID, from): inventory.QualifiedID(n.ID, to)})
	for i := range n.Containers {
		if n.Containers[i].Name == from {
			key := inventory.YAMLKey("ContainerNetwork.Name")
			field := path(inventory.YAMLKey("Node.Containers"), index(i), key)
			ref := scalar(n.Path, field, n.Path+": "+strings.Join(field, "."), nodeOwner(n.ID), n.ID, &n.Containers[i].Name)
			ref.set(to)
			changes = append(changes, Change{Ref: *ref, Old: from, New: to})
			break
		}
	}
	local := func(route string) bool {
		entry, _ := g.Entry(route)
		_, owner, ok := g.Program(entry.Instance, SkipBroken)
		return ok && owner.ID == n.ID
	}
	References(inv, "Route.Also", func(r Ref) {
		if r.Value == from && local(r.Owner) {
			r.set(to)
			changes = append(changes, Change{Ref: r, Old: from, New: to})
		}
	})
	var primary []string
	for _, route := range RoutesInScope(inv, from) {
		if local(route) {
			primary = append(primary, route)
		}
	}
	return changes, primary, nil
}

// LocalScope resolves a shared entry's client scope on the serving node.
func (g *Graph) LocalScope(scope Scope, node inventory.Node) Scope {
	if scope.Kind == NodeScope {
		return g.sourceScope(node.ID, node)
	}
	if scope.Kind == ContainerScope {
		return g.sourceScope(scope.Name, node)
	}
	return scope
}
