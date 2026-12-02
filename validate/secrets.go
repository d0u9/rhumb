package validate

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/secretstore"
)

func ruleSharedSecrets(c *checkContext) {
	type sharedNeed struct{ from, to, port string }
	var needs []sharedNeed
	seenNeed := map[sharedNeed]bool{}
	for e := range c.model.Edges() {
		from := e.Source()
		var wants confgen.UpstreamDecls
		switch {
		case c.model.EdgeSource(e).Kind == derive.SourceRouteUser:
			ei, ok := c.model.ExportInstance(e.FromInstance)
			if !ok {
				continue
			}
			if ei.Export == "" {
				// A device profile's program reads as its own service.
				wants = c.manifests[ei.Service].Upstream
			} else {
				wants = c.exports[confgen.ExportKey(ei.Service, ei.Export)].Upstream
			}
		default:
			inst, ok := c.authored(e.From.Instance)
			if !ok {
				continue
			}
			wants = c.manifests[inst.inst.Service].Upstream
		}
		if !wants.Wants(confgen.UpstreamShared) {
			continue
		}
		// A declaration that says the hop may hand over nothing is not the
		// mistake this rule looks for. See confgen.UpstreamDecl.Optional.
		if wants[confgen.UpstreamShared].Optional {
			continue
		}
		// Shared secrets belong to the hop that owns the credential.
		to := e.Terminal
		if len(c.g.PortSelf(to.Instance, to.Port)) > 0 {
			continue
		}
		n := sharedNeed{from: from, to: to.Instance, port: to.Port}
		if seenNeed[n] {
			continue
		}
		seenNeed[n] = true
		needs = append(needs, n)
	}
	slices.SortFunc(needs, func(a, b sharedNeed) int {
		return cmp.Or(cmp.Compare(a.from, b.from), cmp.Compare(a.to, b.to), cmp.Compare(a.port, b.port))
	})
	for _, n := range needs {
		c.add("instance %q needs the shared secrets of %s:%s, which hands out none",
			n.from, n.to, n.port)
	}
}

func rulePreviousAge(c *checkContext) {
	previousPaths := slices.Sorted(maps.Keys(c.previous))
	for _, path := range previousPaths {
		age := time.Since(c.previous[path])
		if age > sevenDays {
			// Days, not a duration: "15014h0m0s" is a number a reader
			// has to divide before it means anything.
			c.add("%s"+secretstore.PreviousSuffix+": %d days old, over the seven-day limit — finish the rotation or delete it", path, int(age.Hours()/24))
		}
	}
}

// sevenDays is rule 16's staleness limit for a .previous file.
const sevenDays = 7 * 24 * time.Hour
