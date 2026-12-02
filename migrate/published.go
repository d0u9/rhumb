package migrate

import (
	"fmt"

	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

type PublishedChange struct{ Instance, Port, To string }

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
		oldNames[change.key()] = port.Published
		// Published is Names[0]; a change renames that first name only.
		port.Published = change.To
		port.Names[0] = change.To
		inst.Ports[change.Port] = port
	}
	return oldNames, nil
}
