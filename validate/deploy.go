package validate

import (
	"path"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/internal/platform"
	"github.com/d0u9/rhumb/resolve"
)

func ruleRuntime(c *checkContext) {
	for _, id := range c.realIDs {
		inst, _, _ := c.g.Program(id, resolve.SkipBroken)
		if runtime := inst.Runtime; runtime != "" && !slices.Contains(platform.Runtimes(), runtime) {
			c.add("instance %q: runtime %q is not one of %s", id, runtime, strings.Join(platform.Runtimes(), ", "))
		}
	}
}

func ruleNodeBuildOptions(c *checkContext) {
	for _, n := range c.inv.Nodes {
		known := n.Platform
		if known != "" {
			if err := platform.Check(known); err != nil {
				c.add("node %q: %v", n.ID, err)
				known = "" // the service manager's name is still checked.
			}
		}
		if n.ServiceManager != "" {
			if err := platform.CheckServiceManager(known, n.ServiceManager); err != nil {
				c.add("node %q: %v", n.ID, err)
			}
		}
		if d := n.Download; d != "" && d != "build" && d != "install" {
			c.add("node %q: download %q is not build or install", n.ID, d)
		}
	}
}

func ruleDeployShape(c *checkContext) {
	for _, id := range c.realIDs {
		ref, _ := c.authored(id)
		inst := ref.inst
		if inst.Deploy == nil {
			continue
		}
		if !inst.Containerised() {
			// A host process starts no container, but a bundle
			// installs it, and `dir` is where: the one key it may write.
			for _, key := range deployKeys(inst.Deploy) {
				if key != "dir" {
					c.add("instance %q: deploy %q: a %s process starts no container, and its deploy takes only dir, where its bundle installs it",
						id, key, platform.Host)
				}
			}
			if dir, ok := inst.Deploy["dir"]; ok {
				if s, _ := dir.(string); !path.IsAbs(s) {
					c.add("instance %q: deploy dir %v is not an absolute path", id, dir)
				}
			}
			continue
		}
		if !c.manifests[inst.Service].Deploys {
			c.add("instance %q writes deploy values, and service %q has no container section in %s to start it from",
				id, inst.Service, confgen.DeployFilename)
		}
		for _, key := range deployKeys(inst.Deploy) {
			switch key {
			case "port", "ports":
				c.add("instance %q: deploy %q: a port mapping is derived from ports and from the edges into it, and writing one here is a second truth",
					id, key)
			case "secret", "secrets":
				c.add("instance %q: deploy %q: a credential belongs in the rendered configuration, never in deploy",
					id, key)
			}
		}
	}

}
