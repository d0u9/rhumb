package validate

import (
	"fmt"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

// references is every occurrence of a reference kind, read through its one
// declaration in resolve.ReferenceKinds, in the order its owners sort.
func (c *checkContext) references(field inventory.Field) []resolve.Ref {
	var out []resolve.Ref
	resolve.References(c.inv, field, func(r resolve.Ref) { out = append(out, r) })
	slices.SortStableFunc(out, func(a, b resolve.Ref) int { return strings.Compare(a.Owner, b.Owner) })
	return out
}

// targetResolvers says, for each target kind validate resolves, whether a
// reference names something that exists. It is the one place each answer
// is decided. Kinds absent here are resolved where their targets are
// known; see resolvedElsewhere.
var targetResolvers = map[resolve.TargetKind]func(c *checkContext, r resolve.Ref) bool{
	resolve.TargetService: func(c *checkContext, r resolve.Ref) bool { _, ok := c.manifests[r.Value]; return ok },
	resolve.TargetUser:    func(c *checkContext, r resolve.Ref) bool { _, ok := c.inv.Users[r.Value]; return ok },
	resolve.TargetNetwork: func(c *checkContext, r resolve.Ref) bool { return slices.Contains(c.inv.Networks, r.Value) },
	resolve.TargetRoute:   func(c *checkContext, r resolve.Ref) bool { _, ok := c.inv.Routes[r.Value]; return ok },
	resolve.TargetRouteOrSet: func(c *checkContext, r resolve.Ref) bool {
		if set, ok := strings.CutPrefix(r.Value, inventory.SetPrefix); ok {
			_, found := c.inv.Sets[set]
			return found
		}
		_, ok := c.inv.Routes[r.Value]
		return ok
	},
	resolve.TargetProcess: func(c *checkContext, r resolve.Ref) bool {
		_, ok := c.nodeByID[r.Scope].ProcessDecls[r.Value]
		return ok
	},
	resolve.TargetContainerNetwork: func(c *checkContext, r resolve.Ref) bool {
		return slices.ContainsFunc(c.nodeByID[r.Scope].Containers, func(n inventory.ContainerNetwork) bool { return n.Name == r.Value })
	},
	// A credential is one of its owner's; with no such owner it is the
	// owner that is reported, so the credential is not judged.
	resolve.TargetCredential: func(c *checkContext, r resolve.Ref) bool {
		user, known := c.inv.Users[r.Scope]
		return !known || slices.Contains(user.CredentialNames(), r.Value)
	},
}

// resolvedElsewhere is every target kind validate does not resolve, and who
// does.
var resolvedElsewhere = map[resolve.TargetKind]string{
	resolve.TargetHost:       "resolve.Graph.HostProblems reports it, for validation and DNS rendering",
	resolve.TargetRouteName:  "resolve checks against the entry port",
	resolve.TargetRouteScope: "validate checks how a route can enter or be carried in its scope",
	resolve.TargetInstance:   "resolve.Resolve checks hops, links, dials, ingress references and container routers",
	resolve.TargetExport:     "an export is checked against the services a device reaches, by ruleExportsAndProfiles",
	resolve.TargetSelf:       "a self secret is checked against its service's declarations, by ruleServicesSecretsAndPrincipals",
	resolve.TargetInterface:  "inventory.Load reports endpoint interfaces that do not exist, ruleNaming a primary one",
	resolve.TargetAddress:    "inventory.Load reports hosts.yaml addresses that do not exist",
	resolve.TargetName:       "names.yaml targets are checked against every network's names, by ruleNetworksHostsAndDNS",
	resolve.TargetZone:       "ruleNaming reports a host zone naming.zones does not declare",
}

// reportUnresolved adds message(r) for every occurrence r of fields whose
// target of kind does not exist, in owner order.
func (c *checkContext) reportUnresolved(kind resolve.TargetKind, message func(resolve.Ref) string, fields ...inventory.Field) {
	var refs []resolve.Ref
	for _, field := range fields {
		for _, r := range c.references(field) {
			if !targetResolvers[kind](c, r) {
				refs = append(refs, r)
			}
		}
	}
	slices.SortStableFunc(refs, func(a, b resolve.Ref) int { return strings.Compare(a.Owner, b.Owner) })
	for _, r := range refs {
		c.add("%s", message(r))
	}
}

// ownerSays is a message naming the reference's owner and value, in that
// order, as format reads them.
func ownerSays(format string) func(resolve.Ref) string {
	return func(r resolve.Ref) string { return fmt.Sprintf(format, r.Owner, r.Value) }
}
