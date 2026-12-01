package derive

import (
	"maps"
	"slices"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

// derivePrincipals is the user whose credential each authored instance
// carries upstream: the one it writes, or, when it writes none and dials an
// upstream, the one user whose default credential opens every route it
// enters. users.yaml already says who may use those routes; when it names
// one user, the instance can only be carrying that user's credential. With
// none or several, the instance dials as itself.
func derivePrincipals(g *resolve.Graph, manifests map[string]confgen.Manifest) map[string]string {
	inv := g.Inventory()
	entered := map[string][]string{}
	for name := range inv.Routes {
		hops := g.Hops(name)
		if len(hops) < 2 {
			continue
		}
		seen := map[string]bool{}
		for _, hop := range hops[:len(hops)-1] {
			if hop.Instance == "" || seen[hop.Instance] {
				continue
			}
			seen[hop.Instance] = true
			entered[hop.Instance] = append(entered[hop.Instance], name)
		}
	}
	users := slices.Sorted(maps.Keys(inv.Users))
	out := map[string]string{}
	for _, n := range inv.Nodes {
		if n.Broken != "" {
			continue
		}
		for _, inst := range n.Instances {
			if inst.Principal != "" {
				out[inst.ID] = inst.Principal
				continue
			}
			routes := entered[inst.ID]
			if len(manifests[inst.Service].Upstream) == 0 || len(routes) == 0 {
				continue
			}
			var found []string
			for _, key := range users {
				if !slices.ContainsFunc(routes, func(route string) bool {
					_, origin := g.Origin(route)
					return origin || !inv.Users[key].OpensRoute(inventory.DefaultCredential, route)
				}) {
					found = append(found, key)
				}
			}
			if len(found) == 1 {
				out[inst.ID] = found[0]
			}
		}
	}
	return out
}
