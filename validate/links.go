package validate

import (
	"maps"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

func ruleLinkEnds(c *checkContext) {
	if problem := c.inv.ParseProblem(inventory.LinksFilename); problem != "" {
		c.add("links.yaml will not parse: %s", problem)
	}

	names := slices.Sorted(maps.Keys(c.inv.Links))

	// Rule 37: the ends exist, run on different nodes, and their services
	// declare the ends they are.
	for _, name := range names {
		for _, p := range c.g.LinkProblems(name) {
			c.add("%s", p.Message)
		}
		fromID, hop, from, fromNode, to, toNode, ok := c.linkEnd(name)
		if !ok {
			continue
		}
		if fromNode.ID == toNode.ID {
			c.add("link %q: both ends run on %s; two instances on one node need no link", name, fromNode.ID)
		}
		if !c.manifests[from.Service].LinkFrom() {
			c.add("link %q: from %s: service %s does not declare link.from", name, fromID, from.Service)
		}
		if !c.manifests[to.Service].LinkTo() {
			c.add("link %q: to %s: service %s does not declare link.to", name, hop.Instance, to.Service)
		}
	}
}

// linkEnd is a link's two ends when both parse and name running programs.
func (c *checkContext) linkEnd(name string) (fromID string, hop resolve.Hop, from *inventory.Program, fromNode inventory.Node, to *inventory.Program, toNode inventory.Node, ok bool) {
	fromID, hop, parsed := c.g.LinkEnds(name)
	if !parsed {
		return
	}
	from, fromNode, okFrom := c.g.Program(fromID, resolve.SkipBroken)
	to, toNode, okTo := c.g.Program(hop.Instance, resolve.SkipBroken)
	return fromID, hop, from, fromNode, to, toNode, okFrom && okTo
}

func ruleLinkPortExclusive(c *checkContext) {
	toPorts := c.g.LinkPorts()
	for _, name := range c.routeNames {
		for i, hop := range c.g.Hops(name) {
			if hop.Instance != "" && toPorts[hop] {
				c.add("route %q: hop %s is a link's to port; a port is a route's or a link's, never both", name, c.inv.Routes[name].Hops[i])
			}
		}
	}
}

func ruleLinkUnambiguous(c *checkContext) {
	ends := c.g.LinkPeers()
	instances := slices.Sorted(maps.Keys(ends))
	for _, id := range instances {
		nodes := slices.Sorted(maps.Keys(ends[id]))
		for _, node := range nodes {
			if links := ends[id][node]; len(links) > 1 {
				c.add("%s ends links %s whose other end runs on %s; an edge from it there would ride one chosen by nothing",
					id, strings.Join(links, ", "), node)
			}
		}
	}
}
