package validate

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/resolve"
)

func ruleNamedDispatch(c *checkContext) {
	downstreamsOf, fanOutIDs := c.fanOut()
	for _, id := range fanOutIDs {
		if c.model.DispatchesBy(id) != confgen.DispatchName {
			continue
		}
		byName := map[[2]string][]downstream{}
		for _, d := range downstreamsOf[id] {
			name := c.model.RoutePublishedName(d.route, resolve.Hop{Instance: id, Port: d.entry}, d.hop)
			if name == "" {
				c.add("instance %q reaches %s:%s in route %q, which declares no published name to tell it apart from the other downstreams",
					id, d.hop.Instance, d.hop.Port, d.route)
			}
			if name == "" {
				continue
			}
			names := append([]string{name}, c.model.RouteDispatchAliases(d.route, resolve.Hop{Instance: id, Port: d.entry}, d.hop)...)
			for _, dispatch := range names {
				key := [2]string{d.entry, strings.ToLower(strings.TrimSuffix(dispatch, "."))}
				for _, previous := range byName[key] {
					if previous.hop != d.hop && c.model.RouteScopesOverlap(previous.route, d.route) {
						c.add("instance %q port %q dispatches %q to different successors in routes %q and %q with overlapping ingress scopes",
							id, d.entry, dispatch, previous.route, d.route)
					}
				}
				byName[key] = append(byName[key], d)
			}
		}
	}
}

func rulePublishedConflicts(c *checkContext) {
	downstreamsOf, _ := c.fanOut()
	fronted := map[string]bool{}
	for id, ds := range downstreamsOf {
		if c.model.DispatchesBy(id) != confgen.DispatchName {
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
	for _, id := range c.realIDs {
		inst, node, _ := c.g.Program(id, resolve.SkipBroken)
		portNames := slices.Sorted(maps.Keys(inst.Ports))
		for _, name := range portNames {
			if published := c.model.PublishedName(id, name); published != "" {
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
					c.add("published name %q is declared by %s:%s on %s and %s:%s on %s, and one name reaches one machine",
						name, a.instance, a.port, a.node, b.instance, b.port, b.node)
				case a.fronted || b.fronted:
					c.add("published name %q is declared by %s:%s and %s:%s, and a proxy in front of one cannot tell them apart",
						name, a.instance, a.port, b.instance, b.port)
				case a.endpoint == b.endpoint:
					c.add("published name %q is declared by %s:%s and %s:%s, both on %s",
						name, a.instance, a.port, b.instance, b.port, a.endpoint)
				}
			}
		}
	}
}
