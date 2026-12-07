package resolve

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/d0u9/rhumb/diag"
	"github.com/d0u9/rhumb/inventory"
)

// ContainerRouter is the instance ID as written on its node and the
// fixed address it holds on one container network.
type ContainerRouter struct {
	ID      string
	Address string
}

type containerRouterKey struct {
	node, network string
}

func eachContainerRouter(inv *inventory.Root, visit func(*Ref)) {
	networks := inventory.YAMLKey("Node.Containers")
	router := inventory.YAMLKey("ContainerNetwork.Router")
	for i := range inv.Nodes {
		n := &inv.Nodes[i]
		if n.Broken != "" {
			continue
		}
		for j := range n.Containers {
			c := &n.Containers[j]
			if c.Router == "" {
				continue
			}
			owner := fmt.Sprintf("%s: container network %q", nodeOwner(n.ID), c.Name)
			field := path(networks, index(j), router)
			r := scalar(n.Path, field, n.Path+": "+networks+index(j)+"."+router, owner, n.ID, &c.Router)
			r.key = c.Name
			visit(r)
		}
	}
}

func (g *Graph) resolveContainerRouters() {
	References(g.inv, "ContainerNetwork.Router", func(r Ref) {
		router, err := g.resolveContainerRouter(r)
		if err != nil {
			if g.containerRouterProblems == nil {
				g.containerRouterProblems = map[string][]diag.Problem{}
			}
			g.containerRouterProblems[r.Scope] = append(g.containerRouterProblems[r.Scope], referenceProblem("%s: router %q %s", r.Owner, r.Value, err))
			return
		}
		if g.containerRouters == nil {
			g.containerRouters = map[containerRouterKey]ContainerRouter{}
		}
		g.containerRouters[containerRouterKey{r.Scope, r.key}] = router
	})
}

func (g *Graph) resolveContainerRouter(r Ref) (ContainerRouter, error) {
	if inventory.LocalName(r.Value) != r.Value {
		return ContainerRouter{}, fmt.Errorf("must use an instance id local to node %q", r.Scope)
	}
	inst, node, ok := g.Instance(inventory.QualifiedID(r.Scope, r.Value), SkipBroken)
	if !ok {
		// Direct inventory callers can supply an ID without qualifying it.
		inst, node, ok = g.Instance(r.Value, SkipBroken)
	}
	if !ok || node.ID != r.Scope {
		if ok || g.routerNameElsewhere(r.Scope, r.Value) {
			return ContainerRouter{}, fmt.Errorf("names an instance on another node, not on %q", r.Scope)
		}
		return ContainerRouter{}, fmt.Errorf("names no instance on node %q", r.Scope)
	}
	address, joined := inst.Containers[r.key]
	if !inst.Containerised() || !joined {
		return ContainerRouter{}, errors.New("does not join this container network")
	}
	if address == "" {
		return ContainerRouter{}, errors.New("must have a fixed address on this container network")
	}
	network, ok := g.Node(r.Scope, SkipBroken)
	if ok {
		i := slices.IndexFunc(network.Containers, func(c inventory.ContainerNetwork) bool { return c.Name == r.key })
		if i >= 0 && network.Containers[i].FixedAddress(address).Usable() {
			return ContainerRouter{ID: inventory.LocalName(inst.ID), Address: address}, nil
		}
	}
	return ContainerRouter{}, errors.New("must hold a valid fixed address inside this container network's subnet")
}

func (g *Graph) routerNameElsewhere(node, name string) bool {
	for id, entry := range g.instances {
		if ref := entry.healthy; ref.value != nil && ref.node.ID != node && inventory.LocalName(id) == name {
			return true
		}
	}
	return false
}

// ContainerRouter reports the resolved router of network on node, when set.
func (g *Graph) ContainerRouter(node, network string) (ContainerRouter, bool) {
	router, ok := g.containerRouters[containerRouterKey{node, network}]
	return router, ok
}

// ContainerRouterProblems reports invalid router references from Resolve.
func (g *Graph) ContainerRouterProblems() []diag.Problem {
	var problems []diag.Problem
	for _, node := range slices.Sorted(maps.Keys(g.containerRouterProblems)) {
		problems = append(problems, g.containerRouterProblems[node]...)
	}
	return problems
}

// ContainerRouterError is the first unresolved router on node, if any.
func (g *Graph) ContainerRouterError(node string) error {
	if problems := g.containerRouterProblems[node]; len(problems) != 0 {
		return problems[0]
	}
	return nil
}
