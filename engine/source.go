package engine

import (
	"fmt"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/render"
	"github.com/d0u9/rhumb/resolve"
)

// renderSpec is what rendering a target reads, the same record whether the
// target is a service's instance or an export a person carries. sourceFor
// is the one place that tells the two apart.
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

// sourceFor is the render spec of a target: an authored instance, a device
// profile's program or an export.
func (m Renderer) sourceFor(instance string) (renderSpec, error) {
	t, err := m.findTarget(instance)
	if err != nil {
		return renderSpec{}, err
	}
	spec, err := m.specFor(instance, t)
	if err == nil && spec.service && len(spec.files) == 0 {
		err = fmt.Errorf("%s: service %q renders nothing", instance, t.Service)
	}
	return spec, err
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

func (s renderSpec) nodeMap(view contextView) map[string]any {
	if s.node.ID == "" && !view.node {
		return nil
	}
	return nodeValues(s.node)
}
