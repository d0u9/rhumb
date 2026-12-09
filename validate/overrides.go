package validate

import (
	"strings"

	"github.com/d0u9/rhumb/inventory"
)

func ruleOverrides(c *checkContext) {
	checkOverride := func(nodeID, id string) {
		for _, ci := range c.derivedByID[inventory.LocalName(id)] {
			if ci.Node == nodeID {
				return
			}
		}
		c.add("node %q: instance %q overrides nothing this node derives (check the route name)", nodeID, id)
	}
	for _, nodeID := range c.nodeIDsInOrder {
		for _, o := range c.overridesByNode[nodeID] {
			checkOverride(nodeID, o.ID)
			if len(o.Unpinned) > 0 {
				c.add("node %q: override %q sets %s; an override may only set bind, ports and values", nodeID, o.ID, strings.Join(o.Unpinned, ", "))
			}
		}
		for _, p := range c.g.Processes(nodeID) {
			if !p.HasService() {
				checkOverride(nodeID, p.ID)
				if p.Upstream != nil {
					c.add("node %q: override %q sets upstream; an override may only set bind, ports and values", nodeID, p.ID)
				}
			}
		}
	}
	// An instance on an owned node that sets service or role is not a valid
	// override either — it is neither a real instance (those only exist on
	// unowned, service-hosting nodes by convention) nor a bare override.
	for _, nodeID := range c.nodeIDsInOrder {
		n := c.nodeByID[nodeID]
		if n.Owner == "" {
			continue
		}
		for inst := range c.g.Programs(n) {
			c.add("node %q: instance %q sets service or role; an override may only set ports and bind", nodeID, inst.ID)
		}
	}
}
