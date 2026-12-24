package validate

import (
	"strings"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/inventory"
)

// ruleLimits reports limits nothing would enforce. Whether a platform can
// enforce one is its adapter's to say, when a bundle is built.
func ruleLimits(c *checkContext) {
	for _, n := range c.inv.Nodes {
		for _, inst := range n.Instances {
			if n.RunsAs(inst) == inst.ID {
				c.checkProgramLimits(inst.Program)
			} else if inst.Limits != nil {
				c.add("instance %q: limits are of a whole program: write them on process %q, which runs it", inst.ID, inst.Process)
			}
		}
		for _, proc := range c.g.Processes(n.ID) {
			if proc.HasService() {
				c.checkProgramLimits(proc.Program)
			}
		}
	}
}

func (c *checkContext) checkProgramLimits(p inventory.Program) {
	finite := c.manifests[p.Service].LimitsFor(p.Limits).Finite()
	if len(finite) == 0 || !p.Containerised() {
		return
	}
	keys := strings.Join(finite, ", ")
	if section, ok := c.container(p.Service); !ok {
		c.add("instance %q: limits %s: service %q has no container section in %s to start it from, so nothing would enforce them",
			p.ID, keys, p.Service, confgen.DeployFilename)
	} else if section.Compose != "" {
		c.add("instance %q: limits %s: service %q writes its own compose file, which has to set them itself",
			p.ID, keys, p.Service)
	}
}
