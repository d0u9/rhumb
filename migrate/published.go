package migrate

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

type PublishedChange struct{ Instance, Port, To, From string }

func (c PublishedChange) key() string { return c.Instance + ":" + c.Port }

// renameMigrationPublished changes only a port's typed published field in the
// preview snapshot. DNS is external and is never changed here.
func renameMigrationPublished(inv *inventory.Root, g *resolve.Graph, nodeIndex int, sourceNode string, changes []PublishedChange) (map[string]string, error) {
	oldNames := map[string]string{}
	if len(changes) == 0 {
		return oldNames, nil
	}
	node := &inv.Nodes[nodeIndex]
	for _, change := range changes {
		i, ok := migrationAuthoredPosition(g, sourceNode, change.Instance)
		if !ok {
			if p, _, found := g.Process(inventory.QualifiedID(sourceNode, change.Instance), resolve.IncludeBroken); found && p.HasService() {
				return nil, fmt.Errorf("instance %q has no published name on port %q", change.Instance, change.Port)
			}
			return nil, fmt.Errorf("node %q has no authored instance %q", node.ID, change.Instance)
		}
		inst := &node.Instances[i]
		port, ok := inst.Ports[change.Port]
		if !ok || port.Published == "" {
			return nil, fmt.Errorf("instance %q has no published name on port %q", change.Instance, change.Port)
		}
		old := cmp.Or(change.From, port.Published)
		at := slices.Index(port.Names, old)
		if at < 0 {
			return nil, fmt.Errorf("instance %q port %q does not publish %q", change.Instance, change.Port, old)
		}
		if old != change.To && slices.Contains(port.Names, change.To) {
			return nil, fmt.Errorf("instance %q port %q already publishes %q", change.Instance, change.Port, change.To)
		}
		oldNames[change.key()] = old
		port.Names[at] = change.To
		port.Published = port.Names[0]
		inst.Ports[change.Port] = port
	}
	return oldNames, nil
}

func renameRouteEntryNames(inv *inventory.Root, g *resolve.Graph, node string, edits []PublishedChange, oldNames map[string]string) []resolve.Change {
	names := map[string]string{}
	for route := range inv.Routes {
		entry, _ := g.Entry(route)
		for _, edit := range edits {
			if entry.Instance == inventory.QualifiedID(node, edit.Instance) && entry.Port == edit.Port {
				names[inventory.QualifiedID(route, oldNames[edit.key()])] = edit.To
			}
		}
	}
	return resolve.Rename(inv, resolve.TargetRouteName, names)
}
