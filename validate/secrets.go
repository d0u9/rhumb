package validate

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/secretstore"
)

// upstreamNeed is one caller whose declaration the end it reaches leaves unmet.
type upstreamNeed struct{ from, unmet string }

// ruleUpstreamNeeds checks what each caller declares it needs from its
// upstream. An optional declaration says the hop may hand over nothing. See
// confgen.UpstreamDecl.Optional.
func ruleUpstreamNeeds(c *checkContext) {
	var needs []upstreamNeed
	for e := range c.model.Edges() {
		wants, ok := c.edgeWants(e)
		if !ok {
			continue
		}
		if unmet := c.unmetShared(e, wants); unmet != "" {
			needs = append(needs, upstreamNeed{e.Source(), unmet})
		}
		if unmet := c.unmetCertificate(e, wants); unmet != "" {
			needs = append(needs, upstreamNeed{e.Source(), unmet})
		}
	}
	slices.SortFunc(needs, func(a, b upstreamNeed) int {
		return cmp.Or(cmp.Compare(a.from, b.from), cmp.Compare(a.unmet, b.unmet))
	})
	for _, n := range slices.Compact(needs) {
		c.add("instance %q needs %s", n.from, n.unmet)
	}
}

// edgeWants is what the program at the near end of e declares it needs.
func (c *checkContext) edgeWants(e derive.Edge) (confgen.UpstreamDecls, bool) {
	if c.model.EdgeSource(e).Kind == derive.SourceRouteUser {
		ei, ok := c.model.ExportInstance(e.FromInstance)
		if !ok {
			return nil, false
		}
		if ei.Export == "" {
			// A device profile's program reads as its own service.
			return c.manifests[ei.Service].Upstream, true
		}
		return c.exports[confgen.ExportKey(ei.Service, ei.Export)].Upstream, true
	}
	inst, ok := c.authored(e.From.Instance)
	if !ok {
		return nil, false
	}
	return c.manifests[inst.inst.Service].Upstream, true
}

// unmetShared says what is missing of the shared secrets, which belong to the
// hop that owns the credential.
func (c *checkContext) unmetShared(e derive.Edge, wants confgen.UpstreamDecls) string {
	if !wants.Wants(confgen.UpstreamShared) || wants[confgen.UpstreamShared].Optional ||
		len(c.g.PortSelf(e.Terminal.Instance, e.Terminal.Port)) > 0 {
		return ""
	}
	return fmt.Sprintf("the shared secrets of %s:%s, which hands out none", e.Terminal.Instance, e.Terminal.Port)
}

// unmetCertificate says why the certificate of the hop that answers the
// connection cannot be handed over. Nothing says which of several is meant, so
// optional does not excuse them.
func (c *checkContext) unmetCertificate(e derive.Edge, wants confgen.UpstreamDecls) string {
	if !wants.Wants(confgen.UpstreamCertificate) {
		return ""
	}
	end := c.model.ConnectionEnd(e).Instance
	held := len(c.model.Certificates(end))
	if held == 1 || held == 0 && wants[confgen.UpstreamCertificate].Optional {
		return ""
	}
	if held == 0 {
		return fmt.Sprintf("the certificate of %s, which holds none", end)
	}
	return fmt.Sprintf("the certificate of %s, which holds %d", end, held)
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
