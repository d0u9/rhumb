package validate

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
	"github.com/d0u9/rhumb/secretstore"
)

// Input contains the loaded and derived facts that Check reports on.
type Input struct {
	Graph        *resolve.Graph
	Manifests    map[string]confgen.Manifest
	Exports      map[string]confgen.Export
	Dockers      map[string]confgen.Docker
	Model        *derive.Model
	LoadProblems []inventory.Problem
	Previous     map[string]time.Time
	Secrets      *SecretsView
}

// SecretsView holds the comparison with the paths implied by the inventory.
type SecretsView struct {
	NoRoot     bool
	Err        error
	Generated  []secretstore.Path
	Opaque     []secretstore.Path
	Orphaned   []secretstore.Path
	RenameHint bool
}

// Check reports load problems first, then the rules in report order.
func Check(in Input) []Issue {
	c := newCheckContext(in.Graph, in.Manifests, in.Exports, in.Model, in.Previous)
	c.dockers, c.secrets = in.Dockers, in.Secrets
	for _, problem := range in.LoadProblems {
		c.add("%s", problem.Message)
	}
	for _, rule := range rules {
		rule.Check(c)
	}
	return c.issues
}

func ruleDockerDeployKeys(c *checkContext) {
	for _, n := range c.inv.Nodes {
		for inst := range n.Programs() {
			if _, ok := c.dockers[inst.Service]; ok && inst.Deploy != nil {
				if err := confgen.CheckDeployKeys("instance "+strconv.Quote(inst.ID), inst.Deploy); err != nil {
					c.add("%s", err)
				}
			}
		}
	}
}

func ruleServiceRenders(c *checkContext) {
	for _, name := range slices.Sorted(maps.Keys(c.manifests)) {
		if len(c.manifests[name].Renders()) == 0 {
			c.add("service %s: no role declared", name)
		}
	}
}

func ruleSecretStore(c *checkContext) {
	s := c.secrets
	if s == nil {
		return
	}
	if s.NoRoot {
		c.add("no secrets root given: no credential can be read or checked")
		return
	}
	if s.Err != nil {
		c.add("secrets store: %v", s.Err)
		return
	}
	for _, p := range s.Generated {
		c.add("secret missing: %s — run secret sync to generate it", p.String())
	}
	for _, p := range s.Opaque {
		c.add("secret missing: %s — an opaque value, which nothing generates: write the file yourself", p.String())
	}
	for _, p := range s.Orphaned {
		c.add("secret orphaned: %s — nothing implies it; sync never deletes", p.String())
	}
	if s.RenameHint {
		c.add("%s missing and %s orphaned: this may be a rename, which is secret mv rather than a generate",
			pathCount(len(s.Generated)+len(s.Opaque)), pathCount(len(s.Orphaned)))
	}
}

func pathCount(n int) string {
	if n == 1 {
		return "1 path"
	}
	return fmt.Sprintf("%d paths", n)
}
