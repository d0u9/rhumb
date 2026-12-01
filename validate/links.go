package validate

import (
	"maps"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

func ruleLinkEnds(c *checkContext) {
	add := c.add
	manifests := c.manifests
	g := c.g
	inv := c.inv
	if problem := inv.ParseProblem(inventory.LinksFilename); problem != "" {
		add("links.yaml will not parse: %s", problem)
	}

	names := slices.Sorted(maps.Keys(inv.Links))

	// Rule 37: the ends exist, run on different nodes, and their services
	// declare the ends they are.
	toPorts := map[string]bool{}
	// ends[instance][node] is the links instance ends whose other end runs
	// on node, for rule 40.
	ends := map[string]map[string][]string{}
	for _, name := range names {
		for _, p := range g.LinkProblems(name) {
			c.add("%s", p.Message)
		}
		fromID, hop, parsed := g.LinkEnds(name)
		if !parsed {
			continue
		}
		from, fromNode, okFrom := g.Program(fromID, resolve.SkipBroken)
		to, toNode, okTo := g.Program(hop.Instance, resolve.SkipBroken)
		if !okFrom || !okTo {
			continue
		}
		if fromNode.ID == toNode.ID {
			add("link %q: both ends run on %s; two instances on one node need no link", name, fromNode.ID)
		}
		if !manifests[from.Service].LinkFrom() {
			add("link %q: from %s: service %s does not declare link.from", name, fromID, from.Service)
		}
		if !manifests[to.Service].LinkTo() {
			add("link %q: to %s: service %s does not declare link.to", name, hop.Instance, to.Service)
		}
		toPorts[hop.Instance+":"+hop.Port] = true
		for _, pair := range [][2]string{{fromID, toNode.ID}, {hop.Instance, fromNode.ID}} {
			if ends[pair[0]] == nil {
				ends[pair[0]] = map[string][]string{}
			}
			ends[pair[0]][pair[1]] = append(ends[pair[0]][pair[1]], name)
		}
	}

	c.linkToPorts, c.linkEnds = toPorts, ends
}

func ruleLinkPortExclusive(c *checkContext) {
	add := c.add
	g := c.g
	inv := c.inv
	toPorts := c.linkToPorts
	routeNames := c.routeNames
	for _, name := range routeNames {
		for i, hop := range g.Hops(name) {
			if hop.Instance != "" && toPorts[hop.Instance+":"+hop.Port] {
				add("route %q: hop %s is a link's to port; a port is a route's or a link's, never both", name, inv.Routes[name].Hops[i])
			}
		}
	}
}

func ruleLinkUnambiguous(c *checkContext) {
	add := c.add
	ends := c.linkEnds
	instances := slices.Sorted(maps.Keys(ends))
	for _, id := range instances {
		nodes := slices.Sorted(maps.Keys(ends[id]))
		for _, node := range nodes {
			if links := ends[id][node]; len(links) > 1 {
				add("%s ends links %s whose other end runs on %s; an edge from it there would ride one chosen by nothing",
					id, strings.Join(links, ", "), node)
			}
		}
	}
}
