package migrate

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

// renameMigrationInstances changes authored IDs, process members and typed
// route-hop and dial references in the preview snapshot. Opaque values,
// paths and secrets remain manual work.
func renameMigrationInstances(inv *inventory.Root, g *resolve.Graph, nodeIndex int, sourceNode string, changes []Rename) (map[string][]string, error) {
	refs := map[string][]string{}
	if len(changes) == 0 {
		return refs, nil
	}
	node := &inv.Nodes[nodeIndex]
	changesByID := map[string]string{}
	for _, change := range changes {
		i, ok := migrationAuthoredPosition(g, sourceNode, change.From)
		if !ok {
			return nil, fmt.Errorf("node %q has no authored instance %q", node.ID, change.From)
		}
		inst := node.Instances[i]
		refs[change.From] = append(refs[change.From], inst.Path+": id")
		if strings.Contains(filepath.Base(inst.Path), change.From) {
			refs[change.From] = append(refs[change.From], "manual review: filename "+inst.Path+" retains old instance ID")
		}
		if migrationHasInstance(g, sourceNode, change.To) {
			return nil, fmt.Errorf("instance %q already exists", change.To)
		}
		changesByID[node.ID+inventory.QualifiedSep+change.From] = node.ID + inventory.QualifiedSep + change.To
	}
	node.Instances = append([]inventory.Instance(nil), node.Instances...)
	for i := range node.Instances {
		if to := changesByID[node.Instances[i].ID]; to != "" {
			node.Instances[i].ID = to
			node.Instances[i].Name = inventory.LocalName(to)
		}
		if len(node.Instances[i].Members) > 0 {
			members := append([]string(nil), node.Instances[i].Members...)
			for j, member := range members {
				if to := changesByID[member]; to != "" {
					members[j] = to
				}
			}
			node.Instances[i].Members = members
		}
	}
	// A dial names its target the way a hop does, and may live on any node.
	inv.Nodes = append([]inventory.Node(nil), inv.Nodes...)
	for n := range inv.Nodes {
		other := &inv.Nodes[n]
		if n != nodeIndex {
			other.Instances = append([]inventory.Instance(nil), other.Instances...)
		}
		for i := range other.Instances {
			inst := &other.Instances[i]
			var dials map[string]string
			for name, raw := range inst.Dials {
				hop, err := g.Hop(raw)
				if err != nil {
					return nil, err
				}
				to := changesByID[hop.Instance]
				if to == "" {
					continue
				}
				if dials == nil {
					dials = maps.Clone(inst.Dials)
				}
				dials[name] = to + ":" + hop.Port
				refs[hop.Instance] = append(refs[hop.Instance], inst.Path+": "+inventory.LocalName(inst.ID)+".dials."+name)
			}
			if dials != nil {
				inst.Dials = dials
			}
		}
	}
	inv.Routes = cloneRoutes(inv.Routes)
	for name, route := range inv.Routes {
		for i, raw := range route.Hops {
			hop, err := g.Hop(raw)
			if err != nil {
				return nil, err
			}
			if to := changesByID[hop.Instance]; to != "" {
				route.Hops[i] = to + ":" + hop.Port
				refs[hop.Instance] = append(refs[hop.Instance], "routes.yaml: "+name+".hops")
			}
		}
		inv.Routes[name] = route
	}
	// refs are reported by the name the operator gave.
	named := make(map[string][]string, len(refs))
	for from, list := range refs {
		local := inventory.LocalName(from)
		named[local] = append(named[local], list...)
	}
	for from := range named {
		slices.Sort(named[from])
	}
	return named, nil
}

func migrationAuthoredPosition(g *resolve.Graph, node, name string) (int, bool) {
	owner, position, ok := g.AuthoredPosition(node+inventory.QualifiedSep+name, resolve.IncludeBroken)
	if !ok {
		// Direct inventory callers can supply an unqualified local ID.
		owner, position, ok = g.AuthoredPosition(name, resolve.IncludeBroken)
	}
	return position, ok && owner == node
}

func migrationHasInstance(g *resolve.Graph, node, name string) bool {
	_, owner, ok := g.Instance(node+inventory.QualifiedSep+name, resolve.IncludeBroken)
	if !ok {
		_, owner, ok = g.Instance(name, resolve.IncludeBroken)
	}
	return ok && owner.ID == node
}

// renameMigrationNode moves every instance of a renamed node to the new
// node's name, and every hop and dial that reached it with them.
func renameMigrationNode(inv *inventory.Root, g *resolve.Graph, nodeIndex int, oldID, newID string) error {
	if oldID == newID {
		return nil
	}
	requalify := func(raw string) (string, error) {
		hop, err := g.Hop(raw)
		if err != nil {
			return "", err
		}
		node, name, _ := strings.Cut(hop.Instance, inventory.QualifiedSep)
		if node != oldID {
			return raw, nil
		}
		return newID + inventory.QualifiedSep + name + ":" + hop.Port, nil
	}
	node := &inv.Nodes[nodeIndex]
	node.Instances = append([]inventory.Instance(nil), node.Instances...)
	for i := range node.Instances {
		node.Instances[i].ID = newID + inventory.QualifiedSep + inventory.LocalName(node.Instances[i].ID)
		if len(node.Instances[i].Members) > 0 {
			members := append([]string(nil), node.Instances[i].Members...)
			for j, member := range members {
				members[j] = newID + inventory.QualifiedSep + inventory.LocalName(member)
			}
			node.Instances[i].Members = members
		}
	}
	inv.Nodes = append([]inventory.Node(nil), inv.Nodes...)
	for n := range inv.Nodes {
		other := &inv.Nodes[n]
		if n != nodeIndex {
			other.Instances = append([]inventory.Instance(nil), other.Instances...)
		}
		for i := range other.Instances {
			inst := &other.Instances[i]
			if len(inst.Dials) == 0 {
				continue
			}
			dials := make(map[string]string, len(inst.Dials))
			for name, raw := range inst.Dials {
				next, err := requalify(raw)
				if err != nil {
					return err
				}
				dials[name] = next
			}
			inst.Dials = dials
		}
	}
	inv.Routes = cloneRoutes(inv.Routes)
	for name, route := range inv.Routes {
		for i, raw := range route.Hops {
			next, err := requalify(raw)
			if err != nil {
				return err
			}
			route.Hops[i] = next
		}
		inv.Routes[name] = route
	}
	// Routes scoped to the node move with it.
	var scoped []Rename
	for name, route := range inv.Routes {
		if route.Scope == oldID {
			_, local := inventory.RouteScope(name)
			scoped = append(scoped, Rename{From: name, To: newID + inventory.QualifiedSep + local})
		}
	}
	_, err := renameMigrationRoutes(inv, scoped)
	return err
}

func cloneRoutes(routes map[string]inventory.Route) map[string]inventory.Route {
	if routes == nil {
		return nil
	}
	copyOf := make(map[string]inventory.Route, len(routes))
	for name, route := range routes {
		copyOf[name] = inventory.Route{Hops: append([]string(nil), route.Hops...), Scope: route.Scope}
	}
	return copyOf
}
