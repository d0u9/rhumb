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
	c.reportUnresolved(resolve.TargetRoute, ownerSays("%s names route %q, which does not exist"), "Root.Sets")
	checkWritten := func(where string, list []string) {
		for _, entry := range list {
			if set, ok := strings.CutPrefix(entry, inventory.SetPrefix); ok {
				if _, defined := c.inv.Sets[set]; !defined {
					c.add("%s: access names set %q, which users.yaml does not define under sets", where, set)
				}
			}
		}
	}
	for _, key := range c.userKeys {
		u := c.inv.Users[key]
		checkWritten("user "+strconv.Quote(key), u.AccessWritten)
		for _, credential := range u.CredentialNames() {
			checkWritten("user "+strconv.Quote(key)+" credential "+strconv.Quote(credential), u.Credentials[credential].AccessWritten)
		}
	}
}

func ruleRouteScopes(c *checkContext) {
	networks := c.scopeNetworks()
	for _, name := range c.routeNames {
		for _, scope := range c.g.RouteSourceScopes(name) {
			c.checkScopeEntry(name, scope)
		}
	}
	c.checkScopeCredentials(networks)
	c.checkScopeAllowLists()
}

func (c *checkContext) scopeNetworks() map[string]bool {
	networkNames := map[string]bool{}
	for _, n := range c.inv.Networks {
		networkNames[n] = true
	}
	if c.inv.Universal != "" {
		networkNames[c.inv.Universal] = true
	}
	for _, id := range c.nodeIDsInOrder {
		if networkNames[id] {
			c.add("node %q has the name of a network, so a route scope %q is ambiguous", id, id)
		}
		for _, network := range c.nodeByID[id].Containers {
			if networkNames[network.Name] || c.nodeByID[network.Name].ID != "" {
				c.add("node %q: container network %q has the name of a network or a node, so a route scope or a name table %q is ambiguous", id, network.Name, network.Name)
			}
		}
	}
	return networkNames
}

func (c *checkContext) checkScopeEntry(name string, source resolve.Scope) {
	r := c.inv.Routes[name]
	scope := source.Name
	if scope == "" || len(r.Hops) == 0 {
		return
	}
	entry, entryIndex := c.g.Entry(name)
	if entry.Instance == "" {
		return
	}
	program, entryNode, ok := c.g.Program(entry.Instance, resolve.SkipBroken)
	if !ok {
		return
	}
	switch source.Kind {
	case resolve.NetworkScope:
		if _, on := entryNode.Networks[scope]; !on {
			c.add("route %q is scoped to network %q, and its entry %s is on node %q, which has no address there",
				name, scope, r.Hops[entryIndex], entryNode.ID)
		}
	case resolve.NodeScope:
		if scope != entryNode.ID {
			c.add("route %q is scoped to node %q, and its entry %s is on node %q",
				name, scope, r.Hops[entryIndex], entryNode.ID)
		}
	case resolve.ContainerScope:
		if _, joined := program.Containers[scope]; !joined {
			c.add("route %q is scoped to container network %q, and its entry %s does not join it",
				name, scope, r.Hops[entryIndex])
		}
	default:
		c.add("route %q is scoped to %q, which is neither a network, a node, nor a container network of node %q", name, scope, entryNode.ID)
	}
}

// checkScopeCredentials reads only a route's primary scope: a credential
// arrives through it, and also adds no way in a credential must reach.
func (c *checkContext) checkScopeCredentials(networkNames map[string]bool) {
	for _, key := range c.userKeys {
		user := c.inv.Users[key]
		for _, credential := range user.CredentialNames() {
			for _, name := range c.routeNames {
				if c.g.RoutePrimaryScope(name).Kind == resolve.ContainerScope && user.OpensRoute(credential, name) {
					c.add("user %q: credential %q opens route %q, scoped to a container network, which no credential reaches",
						key, credential, name)
				}
			}
		}
	}
	for _, key := range c.userKeys {
		user := c.inv.Users[key]
		for _, credential := range user.CredentialNames() {
			for _, name := range c.routeNames {
				c.checkCredentialReaches(key, credential, name, networkNames)
			}
		}
	}
}

// checkCredentialReaches reports a credential opening a route whose primary
// scope is a network that neither it nor a device carrying it reaches.
func (c *checkContext) checkCredentialReaches(key, credential, route string, networkNames map[string]bool) {
	user := c.inv.Users[key]
	scope := c.g.RoutePrimaryScope(route).Name
	if scope == "" || !networkNames[scope] || scope == c.inv.Universal || !user.OpensRoute(credential, route) {
		return
	}
	reached := slices.Contains(user.Credentials[credential].Reaches, scope)
	for _, id := range c.nodeIDsInOrder {
		n := c.nodeByID[id]
		if n.Owner != key || n.CredentialOr() != credential {
			continue
		}
		if _, on := n.Networks[scope]; on || slices.Contains(n.Reaches, scope) {
			reached = true
		}
	}
	if !reached {
		c.add("user %q: credential %q opens route %q, scoped to network %q, and neither it nor a device carrying it reaches %q: add it to `reaches`",
			key, credential, route, scope, scope)
	}
}

func ruleRouteOwnsIdentity(c *checkContext) {
	for _, routeName := range c.routeNames {
		if err := c.model.RouteIdentityError(routeName); err != nil {
			c.add("%s", err)
		}
	}
}

type downstream struct {
	route string
	entry string
	hop   resolve.Hop
}

func ruleRouteSuccessors(c *checkContext) {
	type successor struct {
		next  resolve.Hop
		route string
	}
	successors := map[string]successor{}
	for _, step := range c.model.Successors() {
		if c.model.FansOut(step.From.Instance) {
			continue // fanOut lists its downstreams.
		}
		if prev, ok := successors[step.From.Instance]; ok {
			if prev.next != step.To {
				c.add("instance %q has different successors in routes %q and %q — rule-based routing is not supported; a service that is one entrance for several routes declares downstreams: many",
					step.From.Instance, prev.route, step.Route)
			}
			continue
		}
		successors[step.From.Instance] = successor{next: step.To, route: step.Route}
	}
}

// fanOut is each fan-out instance's downstreams, in route order, and those
// instances' IDs sorted. It is computed once, on first use, so the rules
// reading it do not depend on registry order.
func (c *checkContext) fanOut() (map[string][]downstream, []string) {
	if c.downstreamsOf != nil {
		return c.downstreamsOf, c.fanOutIDs
	}
	downstreamsOf := map[string][]downstream{}
	for _, step := range c.model.Successors() {
		if c.model.FansOut(step.From.Instance) {
			downstreamsOf[step.From.Instance] = append(downstreamsOf[step.From.Instance], downstream{route: step.Route, entry: step.From.Port, hop: step.To})
		}
	}
	c.downstreamsOf, c.fanOutIDs = downstreamsOf, slices.Sorted(maps.Keys(downstreamsOf))
	return c.downstreamsOf, c.fanOutIDs
}

func rulePortDispatch(c *checkContext) {
	downstreamsOf, fanOutIDs := c.fanOut()
	for _, id := range fanOutIDs {
		if c.model.DispatchesBy(id) != confgen.DispatchPort {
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
				c.add("instance %q dispatches by port, and its port %q has different successors in routes %q and %q: a port listens for one next hop",
					id, d.entry, prev.route, d.route)
			}
		}
	}
}
