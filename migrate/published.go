package migrate

import (
	"fmt"
	"maps"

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
	node.Instances = append([]inventory.Instance(nil), node.Instances...)
	for _, change := range changes {
		i, ok := migrationAuthoredPosition(g, sourceNode, change.Instance)
		if !ok {
			if p, _, found := g.Process(sourceNode+inventory.QualifiedSep+change.Instance, resolve.IncludeBroken); found && p.HasService() {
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
		ports := maps.Clone(inst.Ports)
		// Published is Names[0]; a change renames that first name only.
		port.Published = change.To
		port.Names = append([]string(nil), port.Names...)
		port.Names[0] = change.To
		ports[change.Port] = port
		inst.Ports = ports
	}
	return oldNames, nil
}
