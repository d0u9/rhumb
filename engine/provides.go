package engine

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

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
			// A provider that failed is reported once, here; its readers
			// are not reported again for the values it could not give.
			l.Problems = append(l.Problems, diag.Problem{File: p.Path, Message: err.Error()})
			continue
		}
		l.provided[p.ID] = values
	}
	for _, p := range l.Resolved.AuthoredPrograms(resolve.SkipBroken) {
		if p.Upstream == nil {
			continue
		}
		reach, err := l.resolveValueUpstream(*p)
		if errors.Is(err, errProviderFailed) {
			continue
		}
		if err != nil {
			l.Problems = append(l.Problems, diag.Problem{File: p.Path, Message: p.ID + ".upstream: " + err.Error()})
			continue
		}
		l.valueUpstreams[p.ID] = reach
	}
}

func (m Renderer) providedValues(p inventory.Program, node inventory.Node, declarations map[string]string) (map[string]string, error) {
	var defaults []byte
	if c := m.Data.Deployments[p.Service].Container; c != nil {
		var err error
		if defaults, err = yaml.Marshal(c.Defaults); err != nil {
			return nil, err
		}
	}
	input, err := m.deploymentInput(m.deploymentSpec(p, node), composeTemplate, defaults)
	if err != nil {
		return nil, err
	}
	input.RejectMissingKeys = true
	view := deployView{in: input}
	values := make(map[string]string)
	for _, name := range slices.Sorted(maps.Keys(declarations)) {
		value, err := view.str(declarations[name])
		if err != nil {
			return values, fmt.Errorf("%s provides %q: %w", p.ID, name, err)
		}
		// missingkey=error does not cover index, which yields <no value>.
		if strings.Contains(declarations[name], "{{") && strings.Contains(value, "<no value>") {
			return values, fmt.Errorf("%s provides %q: template resolved a missing value", p.ID, name)
		}
		values[name] = strings.TrimSpace(value)
	}
	return values, nil
}

// errProviderFailed is a value upstream whose provider could not evaluate
// its values; the provider's own problem already says why.
var errProviderFailed = errors.New("provider failed")

func (l Loaded) resolveValueUpstream(inst inventory.Program) (render.Reach, error) {
	p, _, err := l.Resolved.ValueProvider(inst.Upstream.Instance)
	if err != nil {
		return render.Reach{}, err
	}
	if l.Resolved.StartsRoute(inst.ID) {
		return render.Reach{}, errors.New("instance also originates a route")
	}
	if l.Derived.HasEdgesFrom(inst.ID) {
		return render.Reach{}, errors.New("instance also has a route upstream")
	}
	if len(inst.Upstream.Values) == 0 {
		return render.Reach{}, fmt.Errorf("needs at least one value")
	}
	provided, ok := l.provided[p.ID]
	if !ok && len(l.Manifests[p.Service].Provides) > 0 {
		return render.Reach{}, errProviderFailed
	}
	values := make(map[string]any)
	for _, name := range inst.Upstream.Values {
		if _, ok := l.Manifests[p.Service].Provides[name]; !ok {
			return render.Reach{}, fmt.Errorf("%s does not provide %q", p.ID, name)
		}
		value := provided[name]
		if value == "" {
			return render.Reach{}, fmt.Errorf("%s provides an empty %q", p.ID, name)
		}
		values[name] = value
	}
	return render.Reach{Instance: p.ID, Service: p.Service, Values: values}, nil
}
