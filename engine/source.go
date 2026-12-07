package engine

import (
	"fmt"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/render"
	"github.com/d0u9/rhumb/resolve"
)

// renderSpec is what rendering a target reads, the same record whether the
// target is a service's instance, an export a person carries or a
// deployment: specFor and deploymentSpec are where they are told apart.
type renderSpec struct {
	files       []confgen.File
	program     *inventory.Program
	node        inventory.Node
	serviceName string
	// dir is the directory declaring files, relative to the root.
	dir, defaults string
	// partials is the defines the service's templates share, parsed when
	// the root loaded; an export has none.
	partials render.Partials
	wants    confgen.UpstreamDecls
	fansOut  bool
	// service is true for a service's own target: an authored instance or
	// a device profile's program, as opposed to an export.
	service bool
}

// memberSource is the render spec of a process member, which is no target
// of its own and may render nothing alone.
func (m Renderer) memberSource(id string) (renderSpec, error) {
	inst, node, ok := m.Data.Resolved.Instance(id, resolve.IncludeBroken)
	if !ok {
		return renderSpec{}, fmt.Errorf("process member %s: not found", id)
	}
	return m.specFor(id, targetRef{Node: node.ID, Service: inst.Service})
}

// specFor is the one place a service's target and an export become the same
// renderSpec.
func (m Renderer) specFor(instance string, t targetRef) (renderSpec, error) {
	spec := renderSpec{serviceName: t.Service}
	spec.program, spec.node, _ = m.Data.Resolved.Program(instance, resolve.SkipBroken)
	if spec.program == nil {
		if ci, ok := m.Data.Derived.ExportInstance(instance); ok {
			spec.node, _ = m.Data.Resolved.Node(ci.Node, resolve.SkipBroken)
		}
	}
	for _, source := range renderSources {
		if source.matches(t) {
			return source.fill(m, instance, t, spec)
		}
	}
	return renderSpec{}, fmt.Errorf("%s: no render source", instance)
}

type renderSource interface {
	matches(targetRef) bool
	fill(Renderer, string, targetRef, renderSpec) (renderSpec, error)
}

var renderSources = []renderSource{serviceSource{}, exportSource{}}

// deploymentSpec is the render spec of a containerised program's deploy
// files: its own program and node, which deployment always has, and the
// service's fan-out.
func (m Renderer) deploymentSpec(inst inventory.Program, node inventory.Node, defaultsKind string) renderSpec {
	return renderSpec{
		program: &inst, node: node, serviceName: inst.Service,
		defaults: defaultsKind, fansOut: m.Data.Manifests[inst.Service].FansOut(),
	}
}

func (m Renderer) nodeMap(spec renderSpec, view contextView) (map[string]any, error) {
	if spec.node.ID == "" && !view.node {
		return nil, nil
	}
	if err := m.Data.Resolved.ContainerRouterError(spec.node.ID); err != nil {
		return nil, err
	}
	return m.nodeValues(spec.node)
}
