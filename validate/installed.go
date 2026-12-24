package validate

import (
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

// ruleInstalledPrograms reports a program whose deployment would contradict
// the model: a container that dials a loopback it does not have, a port whose
// transport is written two ways, and two programs in one directory.
func ruleInstalledPrograms(c *checkContext) {
	held := map[[2]string]string{}
	for _, id := range c.realIDs {
		program, node, ok := c.g.Runner(id, resolve.SkipBroken)
		if !ok || program.ID != id {
			continue // its process is what is installed.
		}
		if deployment, ok := c.deployments[program.Service]; ok {
			own := program.Containerised() && deployment.Container != nil && deployment.Container.Compose != ""
			c.checkTransports(*program, deployment.Ports, !own)
		}
		dir, _ := program.Deploy["dir"].(string)
		if section, ok := c.container(program.Service); ok && program.Containerised() {
			var err error
			if dir, err = section.WrittenDir(program.Service, program.Deploy); err != nil {
				c.add("instance %q: %v", id, err)
				continue
			}
			c.checkGeneratedContainer(*program, section)
		}
		// What an expression renders to is not known here.
		if dir == "" || strings.Contains(dir, "{{") {
			continue
		}
		key := [2]string{node.ID, path.Clean(dir)}
		if other, taken := held[key]; taken {
			c.add("node %q: instances %q and %q are both installed in %s: give one a deploy.dir of its own", node.ID, other, id, key[1])
			continue
		}
		held[key] = id
	}
}

func (c *checkContext) checkGeneratedContainer(program inventory.Program, section confgen.Container) {
	if section.Compose != "" {
		return // the service's own file says both.
	}
	if len(program.Containers) == 0 {
		for _, to := range c.model.LoopbackTargets(program.ID) {
			c.add("instance %q dials %s:%s at loopback, and its generated container has a network of its own: list a container network in the node's containers", program.ID, to.Instance, to.Port)
		}
	}
}

// checkTransports compares each port's protocol with the transport its
// service's deploy.yaml gives it, however the program runs. all says that a
// service that writes any has to name them all, so that a misspelt one shows.
func (c *checkContext) checkTransports(program inventory.Program, ports map[string]string, all bool) {
	for _, name := range slices.Sorted(maps.Keys(program.Ports)) {
		transport, protocol := ports[name], program.Ports[name].ProtocolOr()
		if transport == "" && len(ports) > 0 && all {
			c.add("instance %q: port %q is not among the ports of service %q in %s, which gives each its transport",
				program.ID, name, program.Service, confgen.DeployFilename)
		}
		if transport != "" && transport != confgen.TransportBoth && transport != protocol {
			c.add("instance %q: port %q is %s, and service %q listens on it as %s in %s: write protocol: %s on the port",
				program.ID, name, protocol, program.Service, transport, confgen.DeployFilename, transport)
		}
	}
}

// protocols is every transport a port of the instance or process id listens
// on, by what the port says and what starts its program.
func (c *checkContext) protocols(id, name string, port inventory.Port) []string {
	var shared confgen.Shared
	if runner, _, ok := c.g.Runner(id, resolve.SkipBroken); ok {
		shared = c.deployments[runner.Service].Shared
	}
	return shared.Transports(name, port.ProtocolOr())
}
