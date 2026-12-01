package validate

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/inventory"
)

func ruleSharedSecrets(c *checkContext) {
	add := c.add
	authored := c.authored
	exports := c.exports
	manifests := c.manifests
	model := c.model
	inv := c.inv
	portSelf := map[string]map[string][]string{}
	for _, n := range inv.Nodes {
		if n.Broken != "" {
			continue
		}
		for inst := range n.Programs() {
			portSelf[inst.ID] = sharedPortSecrets(inst.Ports)
		}
		for _, override := range n.Overrides {
			portSelf[override.ID] = sharedPortSecrets(override.Ports)
		}
	}
	type sharedNeed struct{ from, to, port string }
	var needs []sharedNeed
	seenNeed := map[sharedNeed]bool{}
	for e := range model.Edges() {
		from := e.Source()
		var wants confgen.UpstreamDecls
		switch {
		case model.EdgeSource(e).Kind == derive.SourceRouteUser:
			ei, ok := model.ExportInstance(e.FromInstance)
			if !ok {
				continue
			}
			if ei.Export == "" {
				// A device profile's program reads as its own service.
				wants = manifests[ei.Service].Upstream
			} else {
				wants = exports[confgen.ExportKey(ei.Service, ei.Export)].Upstream
			}
		default:
			inst, ok := authored(e.From.Instance)
			if !ok {
				continue
			}
			wants = manifests[inst.inst.Service].Upstream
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
		to := e.TerminalHop()
		if len(portSelf[to.Instance][to.Port]) > 0 {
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
		add("instance %q needs the shared secrets of %s:%s, which hands out none",
			n.from, n.to, n.port)
	}
}

func rulePreviousAge(c *checkContext) {
	add := c.add
	previous := c.previous
	previousPaths := slices.Sorted(maps.Keys(previous))
	for _, path := range previousPaths {
		age := time.Since(previous[path])
		if age > sevenDays {
			// Days, not a duration: "15014h0m0s" is a number a reader
			// has to divide before it means anything.
			add("%s.previous: %d days old, over the seven-day limit — finish the rotation or delete it", path, int(age.Hours()/24))
		}
	}
}

func sharedPortSecrets(ports inventory.Ports) map[string][]string {
	out := make(map[string][]string, len(ports))
	for name, port := range ports {
		out[name] = port.Self
	}
	return out
}

// sevenDays is rule 16's staleness limit for a .previous file.
const sevenDays = 7 * 24 * time.Hour
