package validate

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/diag"
	"github.com/d0u9/rhumb/resolve"
	"github.com/d0u9/rhumb/secretstore"
)

// Input contains the loaded and derived facts that Check reports on.
type Input struct {
	Graph        *resolve.Graph
	Manifests    map[string]confgen.Manifest
	Exports      map[string]confgen.Export
	Deployments  map[string]confgen.Deployment
	Model        *derive.Model
	LoadProblems []diag.Problem
	Previous     map[string]time.Time
	Secrets      *SecretsView
}

// SecretsView holds the comparison with the paths implied by the inventory.
type SecretsView struct {
	NoRoot     bool
	Err        error
	Generated  []secretstore.Path
	Opaque     []secretstore.Path
	Blocked    []secretstore.Path
	Orphaned   []secretstore.Path
	RenameHint bool
	// Certificates is what is wrong with the certificates that are there.
	Certificates []diag.Problem
}

// Check reports load problems first, then the rules in report order.
func Check(in Input) []Issue {
	c := newCheckContext(in.Graph, in.Manifests, in.Exports, in.Model, in.Previous)
	c.deployments, c.secrets = in.Deployments, in.Secrets
	for _, problem := range in.LoadProblems {
		c.add("%s", problem.Message)
	}
	for _, rule := range registry() {
		rule.Check(c)
	}
	return c.issues
}

func ruleContainerDeployKeys(c *checkContext) {
	for _, n := range c.inv.Nodes {
		for inst := range c.g.Programs(n) {
			if _, ok := c.container(inst.Service); ok && inst.Deploy != nil {
				if err := confgen.CheckDeploy("instance "+strconv.Quote(inst.ID), inst.Deploy); err != nil {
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
	if c.secrets == nil {
		return
	}
	if c.secrets.NoRoot {
		c.add("no secrets root given: no credential can be read or checked")
		return
	}
	if c.secrets.Err != nil {
		c.add("secrets store: %v", c.secrets.Err)
		return
	}
	for _, p := range c.secrets.Generated {
		c.add("secret missing: %s — run secret sync to generate it", p.String())
	}
	for _, p := range c.secrets.Opaque {
		c.add("secret missing: %s — an opaque value, which nothing generates: write the file yourself", p.String())
	}
	for _, p := range c.secrets.Blocked {
		c.add("secret missing: %s — what was made from it is still there: write the file yourself, or delete the rest of that credential and run secret sync", p.String())
	}
	for _, p := range c.secrets.Orphaned {
		c.add("secret orphaned: %s — nothing implies it; sync never deletes", p.String())
	}
	if c.secrets.RenameHint {
		c.add("%s missing and %s orphaned: this may be a rename, which is secret mv rather than a generate",
			pathCount(len(c.secrets.Generated)+len(c.secrets.Opaque)+len(c.secrets.Blocked)), pathCount(len(c.secrets.Orphaned)))
	}
	for _, problem := range c.secrets.Certificates {
		c.add("%s", problem.Message)
	}
}

func pathCount(n int) string {
	if n == 1 {
		return "1 path"
	}
	return fmt.Sprintf("%d paths", n)
}
