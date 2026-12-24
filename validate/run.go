package validate

import (
	"maps"
	"slices"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/resolve"
)

// ruleRunTogether reports a program whose own deploy and whose service say, each
// rightly, what cannot hold together, such as a schedule and a restart. What is
// wrong with a deploy alone is another rule's.
func ruleRunTogether(c *checkContext) {
	for _, id := range c.realIDs {
		program, _, ok := c.g.Runner(id, resolve.SkipBroken)
		if !ok || program.ID != id {
			continue // its process is what runs.
		}
		if deployment, ok := c.deployments[program.Service]; ok && confgen.CheckRun(program.Deploy) == nil {
			if err := deployment.CheckRunOf(program.Deploy, program.Containerised()); err != nil {
				c.add("instance %q, with %s of service %q: %v", id, confgen.DeployFilename, program.Service, err)
			}
		}
	}
	for _, n := range c.inv.Nodes {
		for _, name := range slices.Sorted(maps.Keys(n.Profiles)) {
			p := n.Profiles[name]
			if deployment, ok := c.deployments[p.Runs]; ok && confgen.CheckRun(p.Deploy) == nil {
				if err := deployment.CheckRunOf(p.Deploy, false); err != nil {
					c.add("node %q: profile %q, with %s of service %q: %v", n.ID, name, confgen.DeployFilename, p.Runs, err)
				}
			}
		}
	}
}
