package inventory

import (
	"fmt"
	"slices"
)

// BrokenFiles names every inventory file that would not parse. inventory.Load
// keeps them rather than dropping them, so that an instance which silently
// stopped appearing is reported instead.
func BrokenFiles(inv *Root) []string {
	out := slices.Concat(inv.HostProblems)
	if inv.NamesBroken != "" {
		out = append(out, "names.yaml: "+inv.NamesBroken)
	}
	if inv.HostsBroken != "" {
		out = append(out, "hosts.yaml: "+inv.HostsBroken)
	}
	for _, n := range inv.Nodes {
		if n.Broken != "" {
			out = append(out, fmt.Sprintf("%s: %s", n.Path, n.Broken))
		}
	}
	if inv.UsersBroken != "" {
		out = append(out, "users.yaml: "+inv.UsersBroken)
	}
	if inv.RoutesBroken != "" {
		out = append(out, "routes.yaml: "+inv.RoutesBroken)
	}
	if inv.LinksBroken != "" {
		out = append(out, "links.yaml: "+inv.LinksBroken)
	}
	if inv.NetworksBroken != "" {
		out = append(out, "networks.yaml: "+inv.NetworksBroken)
	}
	return out
}
