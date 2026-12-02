package validate

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

func ruleServicesSecretsAndPrincipals(c *checkContext) {
	checkServiceAndSecrets(c)
	checkUserPrincipals(c)
}

func checkUserPrincipals(c *checkContext) {
	c.reportUnresolved(resolve.TargetUser, ownerSays("%s: principal %q is not a user"), "Instance.Principal")
	principalRouteNames := slices.Sorted(maps.Keys(c.inv.Routes))
	for _, id := range c.realIDs {
		if c.principalOf(id) == "" {
			continue
		}
		user, ok := c.inv.Users[c.principalOf(id)]
		if !ok {
			continue // reported above.
		}
		for _, routeName := range principalRouteNames {
			if origin, ok := c.g.Origin(routeName); ok && origin == id {
				if !slices.Contains(user.CredentialNames(), inventory.DefaultCredential) {
					c.add("instance %q: principal %q has no %q credential for origin route %q",
						id, c.principalOf(id), inventory.DefaultCredential, routeName)
				}
				continue // An origin may use the credential without granting the user the route.
			}
			hops := c.g.Hops(routeName)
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
				c.add("instance %q: principal %q's %q credential has no access to route %q",
					id, c.principalOf(id), inventory.DefaultCredential, routeName)
			}
		}
	}
}

func ruleAccessAndOwners(c *checkContext) {
	c.reportUnresolved(resolve.TargetRoute, ownerSays("%s: access names route %q, which does not exist"), "User.Access")
	for _, key := range c.userKeys {
		user := c.inv.Users[key]
		// A credential chooses among the routes the person already holds.
		// One naming a route they do not have would grant access from the
		// wrong place: access is the person's, and narrowing is all a
		// credential does with it.
		for _, credential := range user.CredentialNames() {
			for _, routeName := range user.Credentials[credential].Access {
				if !slices.Contains(user.Access, routeName) {
					c.add("user %q: credential %q names route %q, which is not one of their routes, which are %s",
						key, credential, routeName, strings.Join(user.Access, ", "))
				}
			}
		}
		// `devices: none` asserts this inventory holds no node file for this
		// person. A node file owned by them contradicts it, and the two say
		// opposite things about whether a missing device is deliberate.
		if c.inv.Users[key].Devices == inventory.DevicesNone {
			var owned []string
			for _, nodeID := range c.nodeIDsInOrder {
				if c.nodeByID[nodeID].Owner == key {
					owned = append(owned, nodeID)
				}
			}
			if len(owned) > 0 {
				c.add("user %q: devices: none says this inventory holds no node file for them, but %s is theirs", key, strings.Join(owned, ", "))
			}
		}
	}
	c.reportUnresolved(resolve.TargetUser, ownerSays("%s: owner %q is not a user"), "Node.Owner")
	// A device names one of its owner's credentials. Naming one they do not
	// keep would file its secret under a name nothing else refers to, and
	// the device would authenticate as somebody who does not exist.
	notTheirs := func(owner, credential string) string {
		return fmt.Sprintf("%q is not one of %q's credentials, which are %s",
			credential, owner, strings.Join(c.inv.Users[owner].CredentialNames(), ", "))
	}
	c.reportUnresolved(resolve.TargetCredential, func(r resolve.Ref) string {
		return r.Owner + ": credential " + notTheirs(r.Scope, r.Value)
	}, "Node.Credential")
	for _, nodeID := range c.nodeIDsInOrder {
		owner := c.nodeByID[nodeID].Owner
		if owner == "" {
			continue
		}
		// One that names none takes the owner's default, which they must
		// keep as well; that is no reference, so it is checked here.
		n := c.nodeByID[nodeID]
		if _, ok := c.inv.Users[owner]; !ok || n.Credential != "" {
			continue
		}
		if credential := n.CredentialOr(); !slices.Contains(c.inv.Users[owner].CredentialNames(), credential) {
			c.add("node %q: credential %s", nodeID, notTheirs(owner, credential))
		}
	}
}

func ruleCarriedCredentials(c *checkContext) {
	c.reportUnresolved(resolve.TargetNetwork, ownerSays("%s reaches unknown network %q"), "Credential.Reaches")
	for _, key := range c.userKeys {
		user := c.inv.Users[key]
		carried := c.model.CarriedCredentials(key)
		for _, credential := range user.CredentialNames() {
			reaches := user.Credentials[credential].Reaches
			if len(reaches) > 0 && !slices.Contains(carried, credential) {
				c.add("user %q: credential %q declares reaches, but a device of theirs names it, and the device's own networks apply", key, credential)
			}

		}
	}
	for _, key := range c.userKeys {
		user := c.inv.Users[key]
		carried := c.model.CarriedCredentials(key)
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
			route, ok := c.inv.Routes[routeName]
			if !ok || len(route.Hops) == 0 {
				continue // rule 6 already reported the missing route.
			}
			if _, origin := c.g.Origin(routeName); origin {
				continue // Reported by resolution.
			}
			hop, _ := c.g.Entry(routeName)
			if hop.Instance == "" {
				continue
			}
			r, ok := c.authored(hop.Instance)
			if !ok {
				continue // rule 4 already reported the missing instance.
			}
			node := c.nodeByID[r.nodeID]
			tried := c.model.CarriedNetworks(key, routeName)
			reachable := false
			for _, network := range tried {
				if _, ok := node.Networks[network]; ok {
					reachable = true
					break
				}
			}
			if !reachable {
				c.add("user %q: route %q enters %q, which has no address on a network reachable by their carried credential (tried: %s)", key, routeName, hop.Instance, strings.Join(tried, ", "))
			}
		}
	}
}

func ruleAccountNames(c *checkContext) {
	type portKey struct{ instance, port string }
	seenPorts := map[portKey]bool{}
	for g := range c.model.Accesses() {
		seenPorts[portKey{g.Instance, g.Port}] = true
	}
	portKeys := slices.SortedFunc(maps.Keys(seenPorts), func(a, b portKey) int {
		return cmp.Or(cmp.Compare(a.instance, b.instance), cmp.Compare(a.port, b.port))
	})
	for _, k := range portKeys {
		byName := map[string]int{}
		for _, p := range c.model.Principals(k.instance, k.port) {
			byName[p.Name]++
		}
		names := slices.Sorted(maps.Keys(byName))
		for _, n := range names {
			if byName[n] > 1 {
				c.add("%s, port %s: account %q is rendered by more than one principal", k.instance, k.port, n)
			}
		}
	}
}
