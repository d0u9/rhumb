package validate

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

func ruleRouteReferences(c *checkContext) {
	for _, p := range c.g.RouteProblems() {
		c.add("%s", p.Message)
	}
}

func ruleAccessSets(c *checkContext) {
	add := c.add
	userKeys := c.userKeys
	inv := c.inv
	setNames := slices.Sorted(maps.Keys(inv.Sets))
	for _, name := range setNames {
		for _, member := range inv.Sets[name] {
			if _, ok := inv.Routes[member]; !ok {
				add("set %q names route %q, which does not exist", name, member)
			}
		}
	}
	checkWritten := func(where string, list []string) {
		for _, entry := range list {
			if set, ok := strings.CutPrefix(entry, inventory.SetPrefix); ok {
				if _, defined := inv.Sets[set]; !defined {
					add("%s: access names set %q, which users.yaml does not define under sets", where, set)
				}
			}
		}
	}
	for _, key := range userKeys {
		u := inv.Users[key]
		checkWritten("user "+strconv.Quote(key), u.AccessWritten)
		for _, c := range u.CredentialNames() {
			checkWritten("user "+strconv.Quote(key)+" credential "+strconv.Quote(c), u.Credentials[c].AccessWritten)
		}
	}
}

func ruleRouteScopes(c *checkContext) {
	networks := c.scopeNetworks()
	containers := c.checkScopeEntries(networks)
	c.checkScopeCredentials(networks, containers)
}

func (c *checkContext) scopeNetworks() map[string]bool {
	add := c.add
	nodeIDsInOrder := c.nodeIDsInOrder
	nodeByID := c.nodeByID
	inv := c.inv
	networkNames := map[string]bool{}
	for _, n := range inv.Networks {
		networkNames[n] = true
	}
	if inv.Universal != "" {
		networkNames[inv.Universal] = true
	}
	for _, id := range nodeIDsInOrder {
		if networkNames[id] {
			add("node %q has the name of a network, so a route scope %q is ambiguous", id, id)
		}
		for _, c := range nodeByID[id].Containers {
			if networkNames[c.Name] || nodeByID[c.Name].ID != "" {
				add("node %q: container network %q has the name of a network or a node, so a route scope or a name table %q is ambiguous", id, c.Name, c.Name)
			}
		}
	}
	return networkNames
}

func (c *checkContext) checkScopeEntries(networkNames map[string]bool) map[string]bool {
	add := c.add
	authored := c.authored
	nodeByID := c.nodeByID
	g := c.g
	inv := c.inv
	containerScope := map[string]bool{}
	routeKeys := c.routeNames
	for _, name := range routeKeys {
		r := inv.Routes[name]
		if r.Scope == "" || len(r.Hops) == 0 {
			continue
		}
		entry, entryIndex := g.Entry(name)
		if entry.Instance == "" {
			continue
		}
		ref, ok := authored(entry.Instance)
		if !ok {
			continue
		}
		entryNode := nodeByID[ref.nodeID]
		switch {
		case networkNames[r.Scope]:
			if _, on := entryNode.Networks[r.Scope]; !on {
				add("route %q is scoped to network %q, and its entry %s is on node %q, which has no address there",
					name, r.Scope, r.Hops[entryIndex], ref.nodeID)
			}
		case nodeByID[r.Scope].ID != "":
			if r.Scope != ref.nodeID {
				add("route %q is scoped to node %q, and its entry %s is on node %q",
					name, r.Scope, r.Hops[entryIndex], ref.nodeID)
			}
		case slices.Contains(entryNode.ContainerNames(), r.Scope):
			containerScope[name] = true
			if _, joined := ref.inst.Containers[r.Scope]; !joined {
				add("route %q is scoped to container network %q, and its entry %s does not join it",
					name, r.Scope, r.Hops[entryIndex])
			}
		default:
			add("route %q is scoped to %q, which is neither a network, a node, nor a container network of node %q", name, r.Scope, ref.nodeID)
		}
	}
	return containerScope
}

func (c *checkContext) checkScopeCredentials(networkNames, containerScope map[string]bool) {
	add := c.add
	userKeys := c.userKeys
	nodeIDsInOrder := c.nodeIDsInOrder
	nodeByID := c.nodeByID
	inv := c.inv
	routeKeys := c.routeNames
	for _, key := range userKeys {
		user := inv.Users[key]
		for _, credential := range user.CredentialNames() {
			for _, name := range routeKeys {
				if containerScope[name] && user.OpensRoute(credential, name) {
					add("user %q: credential %q opens route %q, scoped to a container network, which no credential reaches",
						key, credential, name)
				}
			}
		}
	}
	for _, key := range userKeys {
		user := inv.Users[key]
		for _, credential := range user.CredentialNames() {
			for _, name := range routeKeys {
				scope := inv.Routes[name].Scope
				if scope == "" || !networkNames[scope] || scope == inv.Universal || !user.OpensRoute(credential, name) {
					continue
				}
				reached := slices.Contains(user.Credentials[credential].Reaches, scope)
				for _, id := range nodeIDsInOrder {
					n := nodeByID[id]
					if n.Owner != key || n.CredentialOr() != credential {
						continue
					}
					if _, on := n.Networks[scope]; on || slices.Contains(n.Reaches, scope) {
						reached = true
					}
				}
				if !reached {
					add("user %q: credential %q opens route %q, scoped to network %q, and neither it nor a device carrying it reaches %q: add it to `reaches`",
						key, credential, name, scope, scope)
				}
			}
		}
	}
}

func ruleRouteOwnsIdentity(c *checkContext) {
	add := c.add
	routeNames := c.routeNames
	model := c.model
	for _, routeName := range routeNames {
		if err := model.RouteIdentityError(routeName); err != nil {
			add("%s", err)
		}
	}
}

type downstream struct {
	route string
	entry string
	hop   resolve.Hop
}

func ruleRouteSuccessors(c *checkContext) {
	add := c.add
	routeNames := c.routeNames
	model := c.model
	g := c.g
	inv := c.inv
	type successor struct {
		next, route string
	}
	successors := map[string]successor{}
	downstreamsOf := map[string][]downstream{}
	for _, routeName := range routeNames {
		hops := inv.Routes[routeName].Hops
		_, entryIndex := g.Entry(routeName)
		for i := entryIndex; i+1 < len(hops); i++ {
			cur := g.Hops(routeName)[i]
			if cur.Instance == "" {
				continue // rule 4 already reported this hop.
			}
			if model.FansOut(cur.Instance) {
				next := g.Hops(routeName)[i+1]
				if next.Instance == "" {
					continue // rule 4 again.
				}
				downstreamsOf[cur.Instance] = append(downstreamsOf[cur.Instance], downstream{route: routeName, entry: cur.Port, hop: next})
				continue
			}
			if prev, ok := successors[cur.Instance]; ok {
				if prev.next != hops[i+1] {
					add("instance %q has different successors in routes %q and %q — rule-based routing is not supported; a service that is one entrance for several routes declares downstreams: many",
						cur.Instance, prev.route, routeName)
				}
				continue
			}
			successors[cur.Instance] = successor{next: hops[i+1], route: routeName}
		}
	}

	c.downstreamsOf = downstreamsOf
	c.fanOutIDs = slices.Sorted(maps.Keys(downstreamsOf))
}

func rulePortDispatch(c *checkContext) {
	add := c.add
	fanOutIDs := c.fanOutIDs
	downstreamsOf := c.downstreamsOf
	model := c.model
	for _, id := range fanOutIDs {
		if model.DispatchesBy(id) != confgen.DispatchPort {
			continue
		}
		type seen struct{ route, next string }
		byEntry := map[string]seen{}
		for _, d := range downstreamsOf[id] {
			next := d.hop.Instance + ":" + d.hop.Port
			prev, ok := byEntry[d.entry]
			if !ok {
				byEntry[d.entry] = seen{route: d.route, next: next}
				continue
			}
			if prev.next != next {
				add("instance %q dispatches by port, and its port %q has different successors in routes %q and %q: a port listens for one next hop",
					id, d.entry, prev.route, d.route)
			}
		}
	}
}
