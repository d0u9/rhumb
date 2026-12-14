package validate

import (
	"path"
	"strings"
	"unicode/utf8"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

func ruleRuntime(c *checkContext) {
	for _, id := range c.realIDs {
		inst, _, _ := c.g.Program(id, resolve.SkipBroken)
		switch runtime := inst.Runtime; runtime {
		case "", inventory.RuntimeHost, inventory.RuntimeDocker, inventory.RuntimePodman:
		default:
			c.add("instance %q: runtime %q is not %q, %q or %q",
				id, runtime, inventory.RuntimeHost, inventory.RuntimeDocker, inventory.RuntimePodman)
		}
	}
}

func ruleNodeBuildOptions(c *checkContext) {
	for _, n := range c.inv.Nodes {
		if p := n.Platform; p != "" {
			if os, arch, ok := strings.Cut(p, "/"); !ok || !utf8.ValidString(p) || os == "" || arch == "" || strings.Contains(arch, "/") {
				c.add("node %q: platform %q is not os/arch, such as linux/amd64", n.ID, p)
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
			// A host process renders no deployment file, but a bundle
			// installs it, and `dir` is where: the one key it may write.
			for _, key := range deployKeys(inst.Deploy) {
				if key != "dir" {
					c.add("instance %q: deploy %q: a %s process renders no deployment file, and its deploy takes only dir, where its bundle installs it",
						id, key, inventory.RuntimeHost)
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
			c.add("instance %q writes deploy values, and service %q holds neither a %s/ directory nor a %s to start it from",
				id, inst.Service, confgen.DeployDir, confgen.DockerFilename)
		}
		for _, key := range deployKeys(inst.Deploy) {
			switch key {
			case "port", "ports":
				c.add("instance %q: deploy %q: a port mapping is derived from ports and from the edges into it, and writing one here is the second truth the deployment file removes",
					id, key)
			case "secret", "secrets":
				c.add("instance %q: deploy %q: a deployment file carries no credential — it names the rendered configuration beside it",
					id, key)
			}
		}
	}

}
