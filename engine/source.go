package engine

import (
	"fmt"
	"path/filepath"

	"github.com/d0u9/rhumb/confgen"
)

// renderSpec is what rendering a target reads, the same record whether the
// target is a service's instance or an export a person carries. sourceFor
// is the one place that tells the two apart.
type renderSpec struct {
	files         []confgen.File
	dir, defaults string
	wants         confgen.UpstreamDecls
	fansOut       bool
	// service is true for a service's own target: an authored instance or
	// a device profile's program, as opposed to an export.
	service bool
}

func (m Renderer) sourceFor(instance string) (targetRef, renderSpec, error) {
	t, err := m.findTarget(instance)
	if err != nil {
		return t, renderSpec{}, err
	}
	if t.Export != "" {
		key := confgen.ExportKey(t.Service, t.Export)
		export, ok := m.Data.Exports[key]
		if !ok {
			return t, renderSpec{}, fmt.Errorf("%s: export %q is not defined", instance, t.Export)
		}
		if export.Template == "" {
			return t, renderSpec{}, fmt.Errorf("%s: export %q writes nothing", instance, t.Export)
		}
		return t, renderSpec{
			files: []confgen.File{{Template: export.Template, Output: export.Output}},
			dir:   filepath.Join(m.RootPath, m.Data.ExportDirs[key]), defaults: export.Defaults, wants: export.Upstream,
		}, nil
	}
	manifest, ok := m.Data.Manifests[t.Service]
	if !ok {
		return t, renderSpec{}, fmt.Errorf("%s: service %q is not defined", instance, t.Service)
	}
	files := manifest.Renders()
	if len(files) == 0 {
		return t, renderSpec{}, fmt.Errorf("%s: service %q renders nothing", instance, t.Service)
	}
	return t, renderSpec{
		files: files, dir: filepath.Join(m.RootPath, m.Data.ServiceDirs[t.Service]), defaults: manifest.Defaults,
		wants: manifest.Upstream, fansOut: manifest.FansOut(), service: true,
	}, nil
}
