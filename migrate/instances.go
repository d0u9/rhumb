package migrate

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

// renameMigrationInstances changes authored IDs and every reference to them
// in the preview snapshot. Opaque values, paths and secrets remain manual
// work.
func renameMigrationInstances(inv *inventory.Root, g *resolve.Graph, nodeIndex int, sourceNode string, changes []Rename) (map[string][]string, []resolve.Change, error) {
	refs := map[string][]string{}
	if len(changes) == 0 {
		return refs, nil, nil
	}
	node := &inv.Nodes[nodeIndex]
	changesByID := map[string]string{}
	for _, change := range changes {
		i, ok := migrationAuthoredPosition(g, sourceNode, change.From)
		path := node.Path
		if ok {
			path = node.Instances[i].Path
		} else if p, _, found := g.Process(inventory.QualifiedID(sourceNode, change.From), resolve.IncludeBroken); !found || !p.HasService() {
			return nil, nil, fmt.Errorf("node %q has no authored instance %q", node.ID, change.From)
		}
		refs[change.From] = append(refs[change.From], path+": id")
		if strings.Contains(filepath.Base(path), change.From) {
			refs[change.From] = append(refs[change.From], "manual review: filename "+path+" retains old instance ID")
		}
		if migrationHasInstance(g, sourceNode, change.To) {
			return nil, nil, fmt.Errorf("instance %q already exists", change.To)
		}
		changesByID[inventory.QualifiedID(node.ID, change.From)] = inventory.QualifiedID(node.ID, change.To)
	}
	// References first: each one's location still names the instance as
	// its file does.
	renamed := resolve.Rename(inv, resolve.TargetInstance, changesByID)
	for _, c := range renamed {
		if c.Where != "" {
			from, _, _ := strings.Cut(c.Old, ":")
			local := inventory.LocalName(from)
			refs[local] = append(refs[local], c.Where)
		}
	}
	// A renamed process is its key under `processes` and each member's
	// `process`; resolve.Resolve builds the process again from them.
	for _, c := range resolve.Rename(inv, resolve.TargetProcess, changesByID) {
		renamed = append(renamed, c)
		local := inventory.LocalName(c.Old)
		refs[local] = append(refs[local], c.Where)
	}
	for i := range node.Instances {
		if to := changesByID[node.Instances[i].ID]; to != "" {
			node.Instances[i].ID, node.Instances[i].Name = to, inventory.LocalName(to)
		}
	}
	for from := range refs {
		slices.Sort(refs[from])
	}
	return refs, renamed, nil
}

func migrationAuthoredPosition(g *resolve.Graph, node, name string) (int, bool) {
	owner, position, ok := g.InstancePosition(inventory.QualifiedID(node, name), resolve.IncludeBroken)
	if !ok {
		// Direct inventory callers can supply an unqualified local ID.
		owner, position, ok = g.InstancePosition(name, resolve.IncludeBroken)
	}
	return position, ok && owner == node
}

func migrationHasInstance(g *resolve.Graph, node, name string) bool {
	for _, id := range []string{inventory.QualifiedID(node, name), name} {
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

// renameMigrationNode renames a node and moves every instance, override
// and process on it, and every reference to them, to the new node's name.
// Routes scoped to the node are renamed by the caller with the others.
func renameMigrationNode(inv *inventory.Root, nodeIndex int, newID string) []resolve.Change {
	node := &inv.Nodes[nodeIndex]
	if node.ID == newID {
		return nil
	}
	requalify := func(id string) string { return inventory.QualifiedID(newID, inventory.LocalName(id)) }
	ids := map[string]string{}
	for _, inst := range node.Instances {
		ids[inst.ID] = requalify(inst.ID)
	}
	for _, o := range node.Overrides {
		ids[o.ID] = requalify(o.ID)
	}
	for name := range node.ProcessDecls {
		id := inventory.QualifiedID(node.ID, name)
		ids[id] = requalify(id)
	}
	renamed := resolve.Rename(inv, resolve.TargetInstance, ids)
	renamed = append(renamed, resolve.Rename(inv, resolve.TargetRouteScope, map[string]string{node.ID: newID})...)
	node.ID = newID
	for i := range node.Instances {
		node.Instances[i].ID = ids[node.Instances[i].ID]
	}
	for i := range node.Overrides {
		node.Overrides[i].ID = ids[node.Overrides[i].ID]
	}
	return renamed
}

// combinedRouteRenames gives each original route one final destination.
func combinedRouteRenames(inv *inventory.Root, o Options) []Rename {
	moves := make([]Rename, 0, len(o.Routes))
	explicit := map[string]bool{}
	nodeRename := o.nodeRenames()
	for _, change := range o.Routes {
		explicit[change.From] = true
		change.To = routeDestination(change.From, change.To, nodeRename)
		moves = append(moves, change)
	}
	if len(nodeRename) != 0 {
		for _, name := range resolve.RoutesInScope(inv, o.Node.From) {
			if !explicit[name] {
				moves = append(moves, Rename{From: name, To: routeDestination(name, "", nodeRename)})
			}
		}
	}
	return moves
}
