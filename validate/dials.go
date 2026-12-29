package validate

import (
	"fmt"
	"maps"
	"slices"

	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

func ruleServiceDials(c *checkContext) {
	for _, issue := range c.model.ServiceDialProblems() {
		c.add("%s", issue)
	}
}

func ruleDialTargets(c *checkContext) {
	for _, id := range c.nodeIDsInOrder {
		node := c.nodeByID[id]
		for inst := range c.g.Programs(node) {
			for _, issue := range dialIssues(c.g, c.model, *inst, node) {
				c.add("%s", issue)
			}
		}
	}
}

func dialIssues(g *resolve.Graph, model *derive.Model, from inventory.Program, fromNode inventory.Node) []string {
	var out []string
	dials := model.Dials(from.ID)
	names := slices.AppendSeq(slices.Collect(maps.Keys(dials)), maps.Keys(from.Dials))
	slices.Sort(names)
	names = slices.Compact(names)
	for _, name := range names {
		if p := g.DialProblem(from.ID, name); p.Message != "" {
			out = append(out, p.Message)
			continue
		}
		hop, ok := dials[name]
		if !ok {
			continue
		}
		to, toNode, _ := g.Program(hop.Instance, resolve.SkipBroken)
		if toNode.ID != fromNode.ID {
			out = append(out, fmt.Sprintf("instance %q dials %q at instance %q, on another node: start a route at %[1]q instead", from.ID, name, hop.Instance))
			continue
		}
		if _, _, err := model.ResolveAddress(from, fromNode, *to, toNode); err != nil {
			out = append(out, fmt.Sprintf("instance %q dials %q: %s", from.ID, name, err))
		}
	}
	return out
}
