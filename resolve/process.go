package resolve

import (
	"iter"
	"maps"
	"slices"

	"github.com/d0u9/rhumb/inventory"
)

// Process is a declared process resolved against its node: the runtime its
// members share and their instance IDs.
type Process struct {
	inventory.Program
	Members []string
	service bool
}

// HasMembers reports whether the process has any authored members.
func (p Process) HasMembers() bool { return len(p.Members) > 0 }

// HasService reports whether the process declaration names a service.
func (p Process) HasService() bool { return p.service }

// processesOf builds the runtime of each process node declares, in name
// order. Its ports are its members', which a process keeps distinct; what
// runs it, the container networks it joins and its bind are its first
// member's, which validate requires every member to share. It keeps
// declarations without members so validation can report them. A broken
// node has none.
func processesOf(node inventory.Node) []Process {
	if node.Broken != "" {
		return nil
	}
	var out []Process
	for _, name := range slices.Sorted(maps.Keys(node.ProcessDecls)) {
		out = append(out, processOf(node, name))
	}
	return out
}

func processOf(node inventory.Node, name string) Process {
	decl := node.ProcessDecls[name]
	proc := Process{Program: inventory.Program{
		Name: name, ID: inventory.QualifiedID(node.ID, name), Service: decl.Service,
		Upstream: decl.Upstream, Values: decl.Values, Deploy: decl.Deploy, Limits: decl.Limits, Self: decl.Self, Path: node.Path, Ports: inventory.Ports{},
	}, service: decl.HasService()}
	for _, inst := range node.Instances {
		if inst.Process != name {
			continue
		}
		if len(proc.Members) == 0 {
			proc.Runtime, proc.Containers, proc.Networks, proc.Bind = inst.Runtime, inst.Containers, inst.Networks, inst.Bind
			proc.NetworkOf = inst.NetworkOf
		}
		proc.Members = append(proc.Members, inst.ID)
		for port, p := range inst.Ports {
			// The name a port is published at stays its member's: the
			// process holds the number, not a second claim on the name.
			p.Published, p.Self, p.Names = "", nil, nil
			if _, taken := proc.Ports[port]; !taken {
				proc.Ports[port] = p
			}
		}
	}
	if proc.Runtime == "" {
		proc.Runtime = node.Runtime
	}
	return proc
}

// Processes is every process the node with id declares, in name order;
// none for a broken node.
func (g *Graph) Processes(node string) []Process { return g.nodeProcesses[node] }

// Runner is the program that runs instance id: the process it belongs to, or
// itself. A process runs itself.
func (g *Graph) Runner(id string, policy BrokenPolicy) (*inventory.Program, inventory.Node, bool) {
	if inst, node, ok := g.Instance(id, policy); ok {
		id = node.RunsAs(*inst)
	}
	return g.Program(id, policy)
}

// Programs yields what runs on n: its authored instances, then its
// processes that name a service, in that order.
func (g *Graph) Programs(n inventory.Node) iter.Seq[*inventory.Program] {
	return func(yield func(*inventory.Program) bool) {
		for i := range n.Instances {
			if !yield(&n.Instances[i].Program) {
				return
			}
		}
		if n.Broken != "" {
			return
		}
		procs := g.nodeProcesses[n.ID]
		for i := range procs {
			if p := &procs[i]; p.HasService() && !yield(&p.Program) {
				return
			}
		}
	}
}
