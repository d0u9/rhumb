package derive

import (
	"iter"

	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

// ServicePrograms enumerates authored programs of healthy nodes. With a
// service name it reports only programs of that service.
func (m *Model) ServicePrograms(service string) iter.Seq2[inventory.Node, *inventory.Program] {
	return func(yield func(inventory.Node, *inventory.Program) bool) {
		for node, program := range m.g.AuthoredPrograms(resolve.SkipBroken) {
			if (service == "" || program.Service == service) && !yield(node, program) {
				return
			}
		}
	}
}

// ExportsOn enumerates the derived instances on node.
func (m *Model) ExportsOn(node string) iter.Seq[ExportInstance] {
	return func(yield func(ExportInstance) bool) {
		for instance := range m.ExportInstances() {
			if instance.Node == node && !yield(instance) {
				return
			}
		}
	}
}

// ClientFileCount counts exports entering an instance, one per route and client.
func (m *Model) ClientFileCount(instance string) int {
	count := 0
	for edge := range m.EdgesInto(instance) {
		if m.EdgeSource(edge).Kind == SourceRouteUser {
			count++
		}
	}
	return count
}

// ServiceClientFileCount counts exports entering programs of one service.
func (m *Model) ServiceClientFileCount(service string) int {
	count := 0
	for _, program := range m.ServicePrograms(service) {
		count += m.ClientFileCount(program.ID)
	}
	return count
}
