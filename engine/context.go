package engine

import (
	"fmt"

	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/render"
	"github.com/d0u9/rhumb/secretstore"
)

type deploymentContext int

const (
	programTemplate deploymentContext = iota
	deployTemplate
	composeTemplate
)

// instanceContext builds one instance's part of the render context. mode
// says which template reads it; a deployment template gets overlay as its
// deploy values and no credentials.
func (m Renderer) instanceContext(id string, spec renderSpec, mode deploymentContext, overlay map[string]any) (render.InstanceContext, error) {
	context := render.InstanceContext{
		Name: inventory.LocalName(id), Service: spec.serviceName,
		Instance:  m.instanceData(id, spec, mode),
		Published: m.publishedFor(id), PublishedNames: m.publishedNamesFor(id),
	}
	// Deployment templates see names and topology. They never read
	// credentials or secret-bearing links, dials or upstreams. Compose also
	// has no downstream datasource.
	if mode != composeTemplate {
		context.Downstreams = m.downstreamsFor(id, spec.fansOut)
	}
	if mode != programTemplate {
		context.Instance["runtime"] = spec.program.RuntimeOr()
		context.Instance["deploy"] = overlay
		return context, nil
	}

	var err error
	if m.SecretsDir != "" {
		if context.Self, err = secretstore.ReadSelf(m.SecretsDir, m.secretID(id)); err != nil {
			return render.InstanceContext{}, err
		}
	}
	if context.Principals, err = m.principalsFor(id); err != nil {
		return render.InstanceContext{}, err
	}
	if context.Upstream, context.Upstreams, err = m.renderUpstreams(id, spec); err != nil {
		return render.InstanceContext{}, err
	}
	if context.Links, err = m.linksFor(id); err != nil {
		return render.InstanceContext{}, fmt.Errorf("%s: %w", id, err)
	}
	if context.Dials, err = m.dialsFor(id); err != nil {
		return render.InstanceContext{}, err
	}
	return context, nil
}

func (m Renderer) instanceData(id string, spec renderSpec, mode deploymentContext) map[string]any {
	var name, bind string
	var ports inventory.Ports
	var values map[string]any
	data := map[string]any{}
	if inst := spec.program; inst != nil {
		name, bind, ports, values = inventory.LocalName(inst.ID), inst.Bind, inst.Ports, inst.Values
		data["service"] = inst.Service
		joined := spec.node.JoinedContainers(*inst)
		if len(joined) > 0 {
			containers := make([]any, 0, len(joined))
			for _, c := range joined {
				containers = append(containers, containerValues(c, inst.Containers[c.Name]))
			}
			data["containers"] = containers
		}
		if mode == composeTemplate {
			var subnets []any
			for _, c := range joined {
				subnets = append(subnets, c.Subnet)
			}
			data["subnets"] = subnets
		}
	} else if ci, ok := m.Data.Derived.ExportInstance(id); ok {
		name, bind, ports, values = ci.ID, ci.Bind, ci.Ports, ci.Values
		data["export"] = ci.Export
		if ci.Profile != "" {
			data["profile"] = ci.Profile
		}
	} else {
		return nil
	}
	data["id"], data["bind"] = name, bind
	if len(ports) > 0 {
		data["ports"] = ports.Numbers()
	}
	if len(values) > 0 {
		data["values"] = values
	}
	return data
}

func (m Renderer) deploymentInput(id string, spec renderSpec, mode deploymentContext, defaults []byte) (render.Input, error) {
	// An empty overlay keeps deployment defaults independent of program values.
	overlay := spec.program.Deploy
	if overlay == nil {
		overlay = map[string]any{}
	}
	context, err := m.instanceContext(id, spec, mode, overlay)
	if err != nil {
		return render.Input{}, err
	}
	mapping := map[string]render.Mapping{}
	for port, hm := range m.Data.Derived.Mappings(id) {
		mapping[port] = render.Mapping{Addresses: hm.Addresses, Number: hm.Number}
	}
	names, namesErr := m.names(spec.nodeID)
	return render.Input{
		Target:   render.Target{Service: context.Service, Instance: context.Name},
		Defaults: defaults, DefaultsKind: spec.defaults,
		InstanceContext: context, Node: spec.nodeMap(mode), Names: names, NamesError: namesErr,
		Overlay: overlay, Mapping: mapping,
	}, nil
}
