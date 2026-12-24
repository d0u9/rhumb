package validate

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/internal/platform"
	"github.com/d0u9/rhumb/inventory"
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
		c.checkDirs(n)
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
			// installs it, and `dir` is where. Beside it go the account it runs as and the keys that say how
			// any program is kept running.
			c.checkRunMode(fmt.Sprintf("instance %q", id), inst.Deploy, []string{"dir", "account"})
			_, node, _ := c.g.Program(id, resolve.SkipBroken)
			c.checkHostAccount(fmt.Sprintf("instance %q", id), node, inst.Deploy)
			c.checkHostDir(fmt.Sprintf("instance %q", id), inst.Deploy)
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

// checkHostAccount reports a deploy whose account its node does not have.
func (c *checkContext) checkHostAccount(subject string, node inventory.Node, deploy map[string]any) {
	if _, _, err := node.HostAccount(deploy); err != nil {
		c.add("%s: deploy %v", subject, err)
	}
}

// checkHostDir reports a deploy whose written dir is no absolute path.
func (c *checkContext) checkHostDir(subject string, deploy map[string]any) {
	if _, _, err := (inventory.Node{}).HostDir("", deploy); err != nil {
		c.add("%s: deploy %v", subject, err)
	}
}

// checkDirs reports a directory of node that is no absolute path. Commands may be
// below the home of whoever links them.
func (c *checkContext) checkDirs(n inventory.Node) {
	for _, d := range []struct{ key, dir string }{{"host", n.Dirs.Host}, {"container", n.Dirs.Container}} {
		if d.dir != "" && !path.IsAbs(d.dir) {
			c.add("node %q: dirs.%s %q is not an absolute path", n.ID, d.key, d.dir)
		}
	}
	if d := n.Dirs.Commands; d != "" && !path.IsAbs(d) && !strings.HasPrefix(d, "~/") {
		c.add("node %q: dirs.commands %q is neither an absolute path nor one below ~/", n.ID, d)
	}
}

// checkRunMode reports what is wrong with the deploy of a program that runs as
// a process of its machine: a key that is neither one of RunKeys nor in others,
// or a value of one that means nothing.
func (c *checkContext) checkRunMode(subject string, deploy map[string]any, others []string) {
	takes := append(slices.Clone(others), confgen.RunKeys...)
	for _, key := range deployKeys(deploy) {
		if !slices.Contains(takes, key) {
			c.add("%s: deploy %q: the program is a process of its machine, and starts no container: its deploy takes %s",
				subject, key, strings.Join(takes, ", "))
		}
	}
	if err := confgen.CheckRun(deploy); err != nil {
		c.add("%s: deploy %v", subject, err)
	}
}
