package validate

import (
	"fmt"
	"maps"
	"slices"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/resolve"
)

func ruleNamedDispatch(c *checkContext) {
	add := c.add
	fanOutIDs := c.fanOutIDs
	model := c.model
	downstreamsOf := c.downstreamsOf
	for _, id := range fanOutIDs {
		if model.DispatchesBy(id) != confgen.DispatchName {
			continue
		}
		for _, d := range downstreamsOf[id] {
			if model.PublishedName(d.hop.Instance, d.hop.Port) == "" {
				add("instance %q reaches %s:%s in route %q, which declares no published name to tell it apart from the other downstreams",
					id, d.hop.Instance, d.hop.Port, d.route)
			}
		}
	}
}

func rulePublishedConflicts(c *checkContext) {
	add := c.add
	downstreamsOf := c.downstreamsOf
	realIDs := c.realIDs
	model := c.model
	g := c.g
	fronted := map[string]bool{}
	for id, ds := range downstreamsOf {
		if model.DispatchesBy(id) != confgen.DispatchName {
			continue
		}
		for _, d := range ds {
			fronted[d.hop.Instance+":"+d.hop.Port] = true
		}
	}
	type publishedAt struct {
		node, instance, port, endpoint string
		fronted                        bool
	}
	byName := map[string][]publishedAt{}
	for _, id := range realIDs {
		inst, node, _ := g.Program(id, resolve.SkipBroken)
		portNames := slices.Sorted(maps.Keys(inst.Ports))
		for _, name := range portNames {
			if published := model.PublishedName(id, name); published != "" {
				p := inst.Ports[name]
				byName[published] = append(byName[published], publishedAt{
					node: node.ID, instance: id, port: name,
					endpoint: fmt.Sprintf("%d/%s", p.Number, p.ProtocolOr()),
					fronted:  fronted[id+":"+name],
				})
			}
		}
	}
	publishedNames := slices.Sorted(maps.Keys(byName))
	for _, name := range publishedNames {
		at := byName[name]
		for i := 0; i < len(at); i++ {
			for j := i + 1; j < len(at); j++ {
				a, b := at[i], at[j]
				switch {
				case a.node != b.node:
					add("published name %q is declared by %s:%s on %s and %s:%s on %s, and one name reaches one machine",
						name, a.instance, a.port, a.node, b.instance, b.port, b.node)
				case a.fronted || b.fronted:
					add("published name %q is declared by %s:%s and %s:%s, and a proxy in front of one cannot tell them apart",
						name, a.instance, a.port, b.instance, b.port)
				case a.endpoint == b.endpoint:
					add("published name %q is declared by %s:%s and %s:%s, both on %s",
						name, a.instance, a.port, b.instance, b.port, a.endpoint)
				}
			}
		}
	}
}
