package migrate

import (
	"fmt"

	"github.com/d0u9/rhumb/inventory"
)

type PublishedChange struct{ Instance, Port, To string }

func (c PublishedChange) key() string { return c.Instance + ":" + c.Port }

// renameMigrationPublished changes only a port's typed published field in the
// preview snapshot. DNS is external and is never changed here.
func renameMigrationPublished(inv *inventory.Root, nodeIndex int, changes []PublishedChange) (map[string]string, error) {
	oldNames := map[string]string{}
	if len(changes) == 0 {
		return oldNames, nil
	}
	node := &inv.Nodes[nodeIndex]
	node.Instances = append([]inventory.Instance(nil), node.Instances...)
	for _, change := range changes {
		found := false
		for i, inst := range node.Instances {
			if inventory.LocalName(inst.ID) != change.Instance || inst.Service == "" {
				continue
			}
			port, ok := inst.Ports[change.Port]
			if !ok || port.Published == "" {
				return nil, fmt.Errorf("instance %q has no published name on port %q", change.Instance, change.Port)
			}
			oldNames[change.key()] = port.Published
			ports := make(inventory.Ports, len(inst.Ports))
			for name, value := range inst.Ports {
				ports[name] = value
			}
			// Published is Names[0]; a change renames that first name only.
			port.Published = change.To
			port.Names = append([]string(nil), port.Names...)
			port.Names[0] = change.To
			ports[change.Port] = port
			node.Instances[i].Ports = ports
			found = true
			break
		}
		if !found {
			return nil, fmt.Errorf("node %q has no authored instance %q", node.ID, change.Instance)
		}
	}
	return oldNames, nil
}
