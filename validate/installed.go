package validate

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/internal/platform"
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
		var dir string
		if !program.Containerised() {
			dir = c.hostDir("instance "+strconv.Quote(id), node, program.Service, program.Deploy)
		} else {
			section, ok := c.container(program.Service)
			if !ok {
				continue // no bundle of it is built.
			}
			var err error
			if dir, err = section.WrittenDir(node.InstallDir(true, program.Service), program.Deploy); err != nil {
				c.add("instance %q: %v", id, err)
				continue
			}
			if dir == "" {
				c.add("instance %q: nothing says where it is installed: write dirs.container on node %q, or dir in its deploy", id, node.ID)
			}
			c.checkGeneratedContainer(*program, section)
		}
		c.holdDir(held, node.ID, dir, "instance "+strconv.Quote(id))
	}
	for _, n := range c.inv.Nodes {
		for _, name := range n.ProfileNames() {
			p := n.Profiles[name]
			if c.deployments[p.Runs].Host == nil {
				continue
			}
			dir := c.hostDir(fmt.Sprintf("node %q: profile %q", n.ID, name), n, p.Runs, p.Deploy)
			c.holdDir(held, n.ID, dir, "profile "+strconv.Quote(name))
		}
	}
}

// hostDir is where node installs service with deploy as a process, and reports what of
// the node a bundle of it could not do without. A dir that is no path is another rule's.
func (c *checkContext) hostDir(subject string, node inventory.Node, service string, deploy map[string]any) string {
	c.checkPlatformWritten(subject, service, node)
	dir, _, err := node.HostDir(service, deploy)
	if err != nil || dir != "" || c.deployments[service].Host == nil || node.Platform == "" {
		return dir // without a platform, whoever builds the bundle says which it is.
	}
	if manager, err := platform.ServiceManager(node.Platform, node.ServiceManager); err == nil && !platform.InPlace(manager) {
		c.add("%s: nothing says where it is installed, and %s runs no bundle from where it is unpacked: write dirs.host on node %q, or dir in its deploy", subject, manager, node.ID)
	}
	return ""
}

// checkPlatformWritten reports a program written differently for some platforms on a
// node that does not say which it is.
func (c *checkContext) checkPlatformWritten(subject, service string, node inventory.Node) {
	if host := c.deployments[service].Host; host != nil && len(host.Platforms) > 0 && node.Platform == "" {
		c.add("%s: service %q is written differently for some platforms: write platform on node %q", subject, service, node.ID)
	}
}

// holdDir reports a second program of one node in dir. What an expression renders to
// is not known here.
func (c *checkContext) holdDir(held map[[2]string]string, node, dir, program string) {
	if dir == "" || strings.Contains(dir, "{{") {
		return
	}
	key := [2]string{node, path.Clean(dir)}
	if other, taken := held[key]; taken {
		c.add("node %q: %s and %s are both installed in %s: give one a deploy.dir of its own", node, other, program, key[1])
		return
	}
	held[key] = program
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
