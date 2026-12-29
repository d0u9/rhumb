package validate

import (
	"fmt"
	"maps"
	"strings"

	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

func ruleProcesses(c *checkContext) {
	start := len(c.issues)
	c.reportUnresolved(resolve.TargetProcess, func(r resolve.Ref) string {
		return fmt.Sprintf("%s: process %q is not one of node %q's processes", r.Owner, r.Value, r.Scope)
	}, "Instance.Process")
	checkProcessDeclarations(c)
	checkProcessMembers(c)
	sortIssues(c.issues[start:])
}

func checkProcessDeclarations(c *checkContext) {
	for _, n := range c.inv.Nodes {
		if n.Broken != "" {
			continue
		}
		names := map[string]bool{}
		for _, inst := range n.Instances {
			names[inst.Name] = true

		}
		for _, override := range n.Overrides {
			names[override.Name] = true
		}
		for _, proc := range c.g.Processes(n.ID) {
			if !proc.HasMembers() {
				continue // Rule 43 reports an empty process below.
			}
			if names[proc.Name] {
				c.add("node %q: process %q has an instance's name", n.ID, proc.Name)
			}
			if !proc.HasService() {
				c.add("process %q names no service", proc.ID)
			} else if m, ok := c.manifests[proc.Service]; ok && len(m.Renders()) == 0 {
				c.add("process %q: service %q renders nothing", proc.ID, proc.Service)
			}
		}
	}
}

func checkProcessMembers(c *checkContext) {
	for _, n := range c.inv.Nodes {
		if n.Broken != "" {
			continue
		}
		for name := range n.ProcessDecls {
			members := processMembers(n, name)
			id := inventory.QualifiedID(n.ID, name)
			if len(members) == 0 {
				c.add("process %q: no instance names it", id)
				continue
			}
			first := members[0]
			ports := map[string]string{}
			type bound struct {
				number   int
				protocol string
			}
			numbers := map[bound]string{}
			for _, mb := range members {
				if mb.RuntimeOr() != first.RuntimeOr() || mb.NetworkOf != first.NetworkOf || canonicalAddress(mb.Bind) != canonicalAddress(first.Bind) ||
					strings.Join(mb.ContainerNames(), ",") != strings.Join(first.ContainerNames(), ",") {
					c.add("process %q: %s and %s differ in runtime, network_of, bind or container networks, which one program shares", id, first.ID, mb.ID)
				} else if !maps.EqualFunc(mb.Containers, first.Containers, func(a, b string) bool {
					return canonicalAddress(a) == canonicalAddress(b)
				}) {
					c.add("process %q: %s and %s differ in container addresses, which one program shares", id, first.ID, mb.ID)
				}
				if mb.Deploy != nil {
					c.add("instance %q: deploy is of a whole program: write it on process %q, which runs it", mb.ID, id)
				}
				if !maps.Equal(mb.Networks, first.Networks) {
					c.add("process %q: %s and %s differ in networks, which one program shares", id, first.ID, mb.ID)
				}
				for port, p := range mb.Ports {
					if other, ok := ports[port]; ok {
						c.add("process %q: port %q is both %s's and %s's", id, port, other, mb.ID)
					}
					ports[port] = mb.ID
					for _, protocol := range c.protocols(id, port, p) {
						b := bound{p.Number, protocol}
						if other, ok := numbers[b]; ok && other != mb.ID+":"+port {
							c.add("process %q: %s and %s:%s both listen on %d/%s", id, other, mb.ID, port, p.Number, protocol)
						}
						numbers[b] = mb.ID + ":" + port
					}
				}
			}
		}
	}

}

// processMembers is the authored instances that name process name.
func processMembers(node inventory.Node, name string) []inventory.Program {
	var members []inventory.Program
	for _, inst := range node.Instances {
		if inst.Process == name {
			members = append(members, inst.Program)
		}
	}
	return members
}
