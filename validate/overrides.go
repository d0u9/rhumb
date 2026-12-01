package validate

import (
	"strings"

	"github.com/d0u9/rhumb/inventory"
)

func ruleOverrides(c *checkContext) {
	add := c.add
	derivedByID := c.derivedByID
	overridesByNode := c.overridesByNode
	nodeIDsInOrder := c.nodeIDsInOrder
	nodeByID := c.nodeByID
	checkOverride := func(nodeID, id string) {
		for _, ci := range derivedByID[inventory.LocalName(id)] {
			if ci.Node == nodeID {
				return
			}
		}
		add("node %q: instance %q overrides nothing this node derives (check the route name)", nodeID, id)
	}
	for _, nodeID := range nodeIDsInOrder {
		for _, o := range overridesByNode[nodeID] {
			checkOverride(nodeID, o.ID)
			if len(o.Unpinned) > 0 {
				add("node %q: override %q sets %s; an override may only set bind, ports and values", nodeID, o.ID, strings.Join(o.Unpinned, ", "))
			}
		}
		for _, p := range nodeByID[nodeID].Processes {
			if !p.HasService() {
				checkOverride(nodeID, p.ID)
			}
		}
	}
	// An instance on an owned node that sets service or role is not a valid
	// override either — it is neither a real instance (those only exist on
	// unowned, service-hosting nodes by convention) nor a bare override.
	for _, nodeID := range nodeIDsInOrder {
		n := nodeByID[nodeID]
		if n.Owner == "" {
			continue
		}
		for inst := range n.Programs() {
			add("node %q: instance %q sets service or role; an override may only set ports and bind", nodeID, inst.ID)
		}
	}
}
