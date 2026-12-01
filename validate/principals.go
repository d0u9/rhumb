package validate

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/inventory"
)

func ruleServicesSecretsAndPrincipals(c *checkContext) {
	checkServiceAndSecrets(c)
	checkUserPrincipals(c)
}

func checkUserPrincipals(c *checkContext) {
	add := c.add
	principalOf := c.principalOf
	realIDs := c.realIDs
	g := c.g
	inv := c.inv
	principalRouteNames := slices.Sorted(maps.Keys(inv.Routes))
	for _, id := range realIDs {
		if principalOf(id) == "" {
			continue
		}
		user, ok := inv.Users[principalOf(id)]
		if !ok {
			add("instance %q: principal %q is not a user", id, principalOf(id))
			continue
		}
		for _, routeName := range principalRouteNames {
			if origin, ok := g.Origin(routeName); ok && origin == id {
				continue // An origin may carry the user's credential without granting them the route.
			}
			hops := g.Hops(routeName)
			if len(hops) < 2 {
				continue
			}
			enters := false
			for _, hop := range hops[:len(hops)-1] {
				if hop.Instance != "" && hop.Instance == id {
					enters = true
					break
				}
			}
			if !enters {
				continue
			}
			// The credential derive hands this instance is the
			// principal's DefaultCredential, so the question is whether
			// that one credential opens the route — not whether the person
			// holds it under some other credential that narrows away from
			// it, and not whether they keep a `default` at all.
			if !user.OpensRoute(inventory.DefaultCredential, routeName) {
				add("instance %q: principal %q's %q credential has no access to route %q",
					id, principalOf(id), inventory.DefaultCredential, routeName)
			}
		}
	}
}

func ruleAccessAndOwners(c *checkContext) {
	add := c.add
	userKeys := c.userKeys
	nodeIDsInOrder := c.nodeIDsInOrder
	nodeByID := c.nodeByID
	inv := c.inv
	for _, key := range userKeys {
		user := inv.Users[key]
		for _, routeName := range user.Access {
			if _, ok := inv.Routes[routeName]; !ok {
				add("user %q: access names route %q, which does not exist", key, routeName)
			}
		}
		// A credential chooses among the routes the person already holds.
		// One naming a route they do not have would grant access from the
		// wrong place: access is the person's, and narrowing is all a
		// credential does with it.
		for _, credential := range user.CredentialNames() {
			for _, routeName := range user.Credentials[credential].Access {
				if !slices.Contains(user.Access, routeName) {
					add("user %q: credential %q names route %q, which is not one of their routes, which are %s",
						key, credential, routeName, strings.Join(user.Access, ", "))
				}
			}
		}
		// `devices: none` asserts this inventory holds no node file for this
		// person. A node file owned by them contradicts it, and the two say
		// opposite things about whether a missing device is deliberate.
		if inv.Users[key].Devices == inventory.DevicesNone {
			var owned []string
			for _, nodeID := range nodeIDsInOrder {
				if nodeByID[nodeID].Owner == key {
					owned = append(owned, nodeID)
				}
			}
			if len(owned) > 0 {
				add("user %q: devices: none says this inventory holds no node file for them, but %s is theirs", key, strings.Join(owned, ", "))
			}
		}
	}
	for _, nodeID := range nodeIDsInOrder {
		owner := nodeByID[nodeID].Owner
		if owner == "" {
			continue
		}
		if _, ok := inv.Users[owner]; !ok {
			add("node %q: owner %q is not a user", nodeID, owner)
		}
		// A device names one of its owner's credentials. Naming one they
		// do not keep would file its secret under a name nothing else
		// refers to, and the device would authenticate as somebody who
		// does not exist.
		n := nodeByID[nodeID]
		if owner == "" {
			continue
		}
		if _, ok := inv.Users[owner]; !ok {
			continue // already reported above.
		}
		credential := n.CredentialOr()
		if !slices.Contains(inv.Users[owner].CredentialNames(), credential) {
			add("node %q: credential %q is not one of %q's credentials, which are %s",
				nodeID, credential, owner, strings.Join(inv.Users[owner].CredentialNames(), ", "))
		}
	}
}

func ruleCarriedCredentials(c *checkContext) {
	add := c.add
	authored := c.authored
	userKeys := c.userKeys
	nodeByID := c.nodeByID
	g := c.g
	inv := c.inv
	for _, key := range userKeys {
		user := inv.Users[key]
		carried := credentialsCarriedThemselves(inv, key, user)
		for _, credential := range user.CredentialNames() {
			reaches := user.Credentials[credential].Reaches
			if len(reaches) > 0 && !slices.Contains(carried, credential) {
				add("user %q: credential %q declares reaches, but a device of theirs names it, and the device's own networks apply", key, credential)
			}
			for _, network := range reaches {
				if !slices.Contains(inv.Networks, network) {
					add("user %q: credential %q reaches unknown network %q", key, credential, network)
				}
			}
		}
	}
	for _, key := range userKeys {
		user := inv.Users[key]
		carried := credentialsCarriedThemselves(inv, key, user)
		if len(carried) == 0 {
			continue
		}
		for _, routeName := range user.Access {
			opened := false
			for _, credential := range carried {
				if user.OpensRoute(credential, routeName) {
					opened = true
					break
				}
			}
			if !opened {
				continue
			}
			route, ok := inv.Routes[routeName]
			if !ok || len(route.Hops) == 0 {
				continue // rule 6 already reported the missing route.
			}
			if _, origin := g.Origin(routeName); origin {
				continue // Reported by resolution.
			}
			hop, _ := g.Entry(routeName)
			if hop.Instance == "" {
				continue
			}
			r, ok := authored(hop.Instance)
			if !ok {
				continue // rule 4 already reported the missing instance.
			}
			node := nodeByID[r.nodeID]
			tried := carriedNetworks(inv.Universal, user, carried, routeName)
			reachable := false
			for _, network := range tried {
				if _, ok := node.Networks[network]; ok {
					reachable = true
					break
				}
			}
			if !reachable {
				add("user %q: route %q enters %q, which has no address on a network reachable by their carried credential (tried: %s)", key, routeName, hop.Instance, strings.Join(tried, ", "))
			}
		}
	}
}

func ruleAccountNames(c *checkContext) {
	add := c.add
	model := c.model
	type portKey struct{ instance, port string }
	seenPorts := map[portKey]bool{}
	for g := range model.Accesses() {
		seenPorts[portKey{g.Instance, g.Port}] = true
	}
	portKeys := slices.SortedFunc(maps.Keys(seenPorts), func(a, b portKey) int {
		return cmp.Or(cmp.Compare(a.instance, b.instance), cmp.Compare(a.port, b.port))
	})
	for _, k := range portKeys {
		byName := map[string]int{}
		for _, p := range model.Principals(k.instance, k.port) {
			byName[p.Name]++
		}
		names := slices.Sorted(maps.Keys(byName))
		for _, n := range names {
			if byName[n] > 1 {
				add("%s, port %s: account %q is rendered by more than one principal", k.instance, k.port, n)
			}
		}
	}
}
