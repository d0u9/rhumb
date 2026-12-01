package derive

import (
	"maps"
	"slices"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

// FillPrincipals writes a principal into every instance that dials an
// upstream, writes none, and has exactly one user whose default credential
// opens every route it enters, marking it derived. users.yaml already says
// who may use those routes; when it names one user, the instance can only be
// carrying that user's credential. With none or several, the instance keeps
// dialling as itself unless it writes a principal.
func FillPrincipals(g *resolve.Graph, manifests map[string]confgen.Manifest) {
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

	for ni := range inv.Nodes {
		n := &inv.Nodes[ni]
		if n.Broken != "" {
			continue
		}
		for ii := range n.Instances {
			inst := &n.Instances[ii]
			routes := entered[inst.ID]
			if inst.Principal != "" || len(manifests[inst.Service].Upstream) == 0 || len(routes) == 0 {
				continue
			}
			var found []string
			for _, key := range users {
				opens := true
				for _, route := range routes {
					if !inv.Users[key].OpensRoute(inventory.DefaultCredential, route) {
						opens = false
						break
					}
				}
				if opens {
					found = append(found, key)
				}
			}
			if len(found) == 1 {
				inst.Principal = found[0]
				inst.PrincipalDerived = true
			}
		}
	}
}
