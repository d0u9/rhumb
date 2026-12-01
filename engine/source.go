package engine

import (
	"fmt"
	"path/filepath"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

// renderSpec is what rendering a target reads, the same record whether the
// target is a service's instance or an export a person carries. sourceFor
// is the one place that tells the two apart.
type renderSpec struct {
	files               []confgen.File
	program             *inventory.Program
	node                inventory.Node
	nodeID, serviceName string
	dir, defaults       string
	wants               confgen.UpstreamDecls
	fansOut             bool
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
	spec := renderSpec{nodeID: t.Node, serviceName: t.Service}
	spec.program, spec.node, _ = m.Data.Resolved.Program(instance, resolve.SkipBroken)
	if spec.program == nil {
		if ci, ok := m.Data.Derived.ExportInstance(instance); ok {
			spec.node, _ = m.Data.Resolved.Node(ci.Node, resolve.SkipBroken)
		}
	}
	if t.Export != "" {
		key := confgen.ExportKey(t.Service, t.Export)
		export, ok := m.Data.Exports[key]
		if !ok {
			return renderSpec{}, fmt.Errorf("%s: export %q is not defined", instance, t.Export)
		}
		if export.Template == "" {
			return renderSpec{}, fmt.Errorf("%s: export %q writes nothing", instance, t.Export)
		}
		spec.files = []confgen.File{{Template: export.Template, Output: export.Output}}
		spec.dir = filepath.Join(m.RootPath, m.Data.ExportDirs[key])
		spec.defaults, spec.wants = export.Defaults, export.Upstream
		return spec, nil
	}
	manifest, ok := m.Data.Manifests[t.Service]
	if !ok {
		return renderSpec{}, fmt.Errorf("%s: service %q is not defined", instance, t.Service)
	}
	spec.files = manifest.Renders()
	spec.dir = filepath.Join(m.RootPath, m.Data.ServiceDirs[t.Service])
	spec.defaults, spec.wants = manifest.Defaults, manifest.Upstream
	spec.fansOut, spec.service = manifest.FansOut(), true
	return spec, nil
}

func (s renderSpec) nodeMap(mode deploymentContext) map[string]any {
	if s.node.ID == "" && mode != composeTemplate {
		return nil
	}
	return nodeValues(s.node)
}
