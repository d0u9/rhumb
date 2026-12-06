package engine

import (
	"fmt"
)

type serviceSource struct{}

func (serviceSource) matches(t targetRef) bool { return t.Export == "" }

func (serviceSource) fill(m Renderer, instance string, t targetRef, spec renderSpec) (renderSpec, error) {

	manifest, ok := m.Data.Manifests[t.Service]
	if !ok {
		return renderSpec{}, fmt.Errorf("%s: service %q is not defined", instance, t.Service)
	}
	spec.files = manifest.Renders()
	spec.dir = m.Data.ServiceDirs[t.Service]
	spec.partials = m.Data.templates[t.Service].partials
	spec.defaults, spec.wants = manifest.Defaults, manifest.Upstream
	spec.fansOut, spec.service = manifest.FansOut(), true
	return spec, nil
}
