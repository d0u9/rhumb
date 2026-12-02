package engine

import (
	"fmt"
	"path/filepath"

	"github.com/d0u9/rhumb/confgen"
)

type exportSource struct{}

func (exportSource) matches(t targetRef) bool { return t.Export != "" }

func (exportSource) fill(m Renderer, instance string, t targetRef, spec renderSpec) (renderSpec, error) {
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
