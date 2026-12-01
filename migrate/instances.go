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
		path := node.Path
		if ok {
			path = node.Instances[i].Path
		} else if p, _, found := g.Process(sourceNode+inventory.QualifiedSep+change.From, resolve.IncludeBroken); !found || !p.HasService() {
			return nil, fmt.Errorf("node %q has no authored instance %q", node.ID, change.From)
		}
		refs[change.From] = append(refs[change.From], path+": id")
		if strings.Contains(filepath.Base(path), change.From) {
			refs[change.From] = append(refs[change.From], "manual review: filename "+path+" retains old instance ID")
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
	}
	node.Processes = append([]inventory.Process(nil), node.Processes...)
	for i := range node.Processes {
		proc := &node.Processes[i]
		if to := changesByID[proc.ID]; to != "" {
			proc.ID, proc.Name = to, inventory.LocalName(to)
		}
		proc.Members = append([]string(nil), proc.Members...)
		for j, member := range proc.Members {
			if to := changesByID[member]; to != "" {
				proc.Members[j] = to
			}
		}
	}
	// A dial names its target the way a hop does, and may live on any node.
	inv.Nodes = append([]inventory.Node(nil), inv.Nodes...)
	for n := range inv.Nodes {
		other := &inv.Nodes[n]
		if n != nodeIndex {
			other.Instances = append([]inventory.Instance(nil), other.Instances...)
			other.Processes = append([]inventory.Process(nil), other.Processes...)
		}
		other.Overrides = append([]inventory.Override(nil), other.Overrides...)
		for inst := range other.Programs() {
			dials, err := renameDials(g, *inst, changesByID, refs)
			if err != nil {
				return nil, err
			}
			if dials != nil {
				inst.Dials = dials
			}
		}
		for i := range other.Overrides {
			o := &other.Overrides[i]
			dials, err := renameDials(g, o.Pinned(), changesByID, refs)
			if err != nil {
				return nil, err
			}
			if dials != nil {
				o.Unpinnable.Dials = dials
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

func renameDials(g *resolve.Graph, program inventory.Program, changes map[string]string, refs map[string][]string) (map[string]string, error) {
	var dials map[string]string
	for name, raw := range program.Dials {
		hop, err := g.Hop(raw)
		if err != nil {
			return nil, err
		}
		to := changes[hop.Instance]
		if to == "" {
			continue
		}
		if dials == nil {
			dials = maps.Clone(program.Dials)
		}
		dials[name] = to + ":" + hop.Port
		refs[hop.Instance] = append(refs[hop.Instance], program.Path+": "+inventory.LocalName(program.ID)+".dials."+name)
	}
	return dials, nil
}

func migrationAuthoredPosition(g *resolve.Graph, node, name string) (int, bool) {
	owner, position, ok := g.InstancePosition(node+inventory.QualifiedSep+name, resolve.IncludeBroken)
	if !ok {
		// Direct inventory callers can supply an unqualified local ID.
		owner, position, ok = g.InstancePosition(name, resolve.IncludeBroken)
	}
	return position, ok && owner == node
}

func migrationHasInstance(g *resolve.Graph, node, name string) bool {
	for _, id := range []string{node + inventory.QualifiedSep + name, name} {
		if _, owner, ok := g.Instance(id, resolve.IncludeBroken); ok && owner.ID == node {
			return true
		}
		if _, owner, ok := g.Override(id, resolve.IncludeBroken); ok && owner.ID == node {
			return true
		}
		if _, owner, ok := g.Process(id, resolve.IncludeBroken); ok && owner.ID == node {
			return true
		}
	}
	return false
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
	}
	node.Overrides = append([]inventory.Override(nil), node.Overrides...)
	for i := range node.Overrides {
		o := &node.Overrides[i]
		o.ID = newID + inventory.QualifiedSep + inventory.LocalName(o.ID)
	}
	node.Processes = append([]inventory.Process(nil), node.Processes...)
	for i := range node.Processes {
		proc := &node.Processes[i]
		proc.ID = newID + inventory.QualifiedSep + inventory.LocalName(proc.ID)
		proc.Members = append([]string(nil), proc.Members...)
		for j, member := range proc.Members {
			proc.Members[j] = newID + inventory.QualifiedSep + inventory.LocalName(member)
		}
	}
	inv.Nodes = append([]inventory.Node(nil), inv.Nodes...)
	for n := range inv.Nodes {
		other := &inv.Nodes[n]
		if n != nodeIndex {
			other.Instances = append([]inventory.Instance(nil), other.Instances...)
			other.Processes = append([]inventory.Process(nil), other.Processes...)
		}
		if n != nodeIndex {
			other.Overrides = append([]inventory.Override(nil), other.Overrides...)
		}
		for inst := range other.Programs() {
			dials, err := requalifyDials(inst.Dials, requalify)
			if err != nil {
				return err
			}
			inst.Dials = dials
		}
		for i := range other.Overrides {
			o := &other.Overrides[i]
			dials, err := requalifyDials(o.Unpinnable.Dials, requalify)
			if err != nil {
				return err
			}
			o.Unpinnable.Dials = dials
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

func requalifyDials(source map[string]string, requalify func(string) (string, error)) (map[string]string, error) {
	if len(source) == 0 {
		return source, nil
	}
	dials := make(map[string]string, len(source))
	for name, raw := range source {
		next, err := requalify(raw)
		if err != nil {
			return nil, err
		}
		dials[name] = next
	}
	return dials, nil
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
