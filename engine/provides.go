package engine

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/diag"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/render"
	"github.com/d0u9/rhumb/resolve"
)

// ResolveProvidedValues evaluates provider values against the current inventory,
// then resolves consumers. Migration calls it again after editing the inventory.
func (l *Loaded) ResolveProvidedValues() {
	l.provided, l.valueUpstreams = nil, nil
	renderer := Renderer{Data: *l}
	l.provided = make(map[string]map[string]string)
	l.valueUpstreams = make(map[string]render.Reach)
	for node, p := range l.Resolved.AuthoredPrograms(resolve.SkipBroken) {
		declarations := l.Manifests[p.Service].Provides
		if len(declarations) == 0 {
			continue
		}
		values, err := renderer.providedValues(*p, node, declarations)
		if err != nil {
			l.Problems = append(l.Problems, diag.Problem{File: p.Path, Message: err.Error()})
		}
		l.provided[p.ID] = values
	}
	for _, p := range l.Resolved.AuthoredPrograms(resolve.SkipBroken) {
		if p.Upstream == nil {
			continue
		}
		reach, err := l.resolveValueUpstream(*p)
		if err != nil {
			l.Problems = append(l.Problems, diag.Problem{File: p.Path, Message: p.ID + ".upstream: " + err.Error()})
			continue
		}
		l.valueUpstreams[p.ID] = reach
	}
}

func (m Renderer) providedValues(p inventory.Program, node inventory.Node, declarations map[string]string) (map[string]string, error) {
	defaults, err := yaml.Marshal(m.Data.Dockers[p.Service].Defaults)
	if err != nil {
		return nil, err
	}
	input, err := m.deploymentInput(m.deploymentSpec(p, node, confgen.DefaultsDocument), composeTemplate, defaults)
	if err != nil {
		return nil, err
	}
	input.RejectMissingKeys = true
	view := dockerView{in: input}
	values := make(map[string]string)
	for _, name := range slices.Sorted(maps.Keys(declarations)) {
		value, err := view.str(declarations[name])
		if err != nil {
			return values, fmt.Errorf("%s provides %q: %w", p.ID, name, err)
		}
		if strings.Contains(declarations[name], "{{") && strings.Contains(value, "<no value>") {
			return values, fmt.Errorf("%s provides %q: template resolved a missing value", p.ID, name)
		}
		values[name] = strings.TrimSpace(value)
	}
	return values, nil
}

func (l Loaded) resolveValueUpstream(inst inventory.Program) (render.Reach, error) {
	p, _, err := l.Resolved.ValueProvider(inst.Upstream.Instance)
	if err != nil {
		return render.Reach{}, err
	}
	if l.Resolved.StartsRoute(inst.ID) {
		return render.Reach{}, fmt.Errorf("instance also has a route upstream")
	}
	for range l.Derived.EdgesFrom(inst.ID) {
		return render.Reach{}, fmt.Errorf("instance also has a route upstream")
	}
	if len(inst.Upstream.Values) == 0 {
		return render.Reach{}, fmt.Errorf("needs at least one value")
	}
	values := make(map[string]any)
	for _, name := range inst.Upstream.Values {
		if _, ok := l.Manifests[p.Service].Provides[name]; !ok {
			return render.Reach{}, fmt.Errorf("%s does not provide %q", p.ID, name)
		}
		value := l.provided[p.ID][name]
		if value == "" {
			return render.Reach{}, fmt.Errorf("%s provides an empty %q", p.ID, name)
		}
		values[name] = value
	}
	return render.Reach{Instance: p.ID, Service: p.Service, Values: values}, nil
}
