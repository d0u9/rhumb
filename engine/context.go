package engine

import (
	"fmt"
	"maps"

	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/render"
)

// contextView is what one kind of template is given of an instance. Each
// kind is one value below; code reads the fields and never asks which kind
// it is.
type contextView struct {
	// credentials gives secrets, principals, upstreams, links and dials.
	credentials bool
	// downstreams gives a fan-out instance's downstreams.
	downstreams bool
	// deployment gives the runtime and deploy values, and no credentials.
	deployment bool
	// subnets gives each joined container network's subnet.
	subnets bool
	// node gives the node's values even for a target with no node.
	node bool
}

var (
	programTemplate = contextView{credentials: true, downstreams: true}
	composeTemplate = contextView{deployment: true, subnets: true, node: true}
	// profileTemplate is composeTemplate for a device profile, which writes
	// no deploy and joins no container network.
	profileTemplate = contextView{node: true}
)

// instanceContext builds one instance's part of the render context. view
// says what the template reading it is given; a deployment view gets overlay
// as its deploy values.
func (m Renderer) instanceContext(id string, spec renderSpec, view contextView, overlay map[string]any) (render.InstanceContext, error) {
	context := render.InstanceContext{
		Name: inventory.LocalName(id), Service: spec.serviceName,
		Instance:  m.instanceData(id, spec, view),
		Published: m.publishedFor(id), PublishedNames: m.publishedNamesFor(id),
		Listen: m.listensFor(spec.program),
	}
	if view.downstreams {
		context.Downstreams = m.downstreamsFor(id, spec.fansOut)
	}
	if view.deployment {
		context.Instance["runtime"] = spec.program.RuntimeOr()
		context.Instance["deploy"] = overlay
	}
	// Deployment expressions see names and topology, never credentials or
	// the secret-bearing links, dials and upstreams.
	if !view.credentials {
		return context, nil
	}

	var err error
	if m.Secrets != nil {
		if context.Self, err = m.Secrets.Self(id); err != nil {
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

// listensFor is where program itself listens, by port; none for a derived file.
func (m Renderer) listensFor(program *inventory.Program) map[string][]string {
	if program == nil || len(program.Ports) == 0 {
		return nil
	}
	out := make(map[string][]string, len(program.Ports))
	for port := range program.Ports {
		out[port] = m.Data.Derived.Listens(program.ID, port)
	}
	return out
}

func (m Renderer) instanceData(id string, spec renderSpec, view contextView) map[string]any {
	var name, bind string
	var ports inventory.Ports
	var values map[string]any
	data := map[string]any{}
	if provided := m.Data.provided[id]; len(provided) != 0 {
		data["provides"] = maps.Clone(provided)
	}
	if inst := spec.program; inst != nil {
		name, bind, ports, values = inventory.LocalName(inst.ID), inst.Bind, inst.Ports, inst.Values
		data["service"] = inst.Service
		if inst.NetworkOf != "" {
			data["network_of"] = inst.NetworkOf
		}
		joined := spec.node.JoinedContainers(*inst)
		if len(joined) > 0 {
			containers := make([]any, 0, len(joined))
			for _, c := range joined {
				containers = append(containers, containerValues(c, inst.Containers[c.Name]))
			}
			data["containers"] = containers
		}
		if view.subnets {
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
		if published := m.publishedWithScopes(id, ports); len(published) != 0 {
			data["published"] = published
		}
	}
	if len(values) > 0 {
		data["values"] = values
	}
	return data
}

// profileInput is the context the deploy.yaml of a device profile's program is
// rendered with. Like deploymentInput's it holds no credential: what it gives
// ends up in a command line.
func (m Renderer) profileInput(id string, spec renderSpec) (render.Input, error) {
	context, err := m.instanceContext(id, spec, profileTemplate, nil)
	if err != nil {
		return render.Input{}, err
	}
	node, nodeErr := m.nodeMap(spec, profileTemplate)
	input := render.Input{
		Target:       render.Target{Service: context.Service, Instance: context.Name},
		DefaultsKind: spec.defaults, InstanceContext: context, Node: node, NodeError: nodeErr,
	}
	m.setNames(&input, spec.node.ID)
	return input, nil
}

// deploymentInput is the context the deploy.yaml of a containerised program is
// rendered with.
func (m Renderer) deploymentInput(spec renderSpec, view contextView, defaults []byte) (render.Input, error) {
	id := spec.program.ID
	// An empty overlay keeps deployment defaults independent of program values.
	overlay := spec.program.Deploy
	if overlay == nil {
		overlay = map[string]any{}
	}
	context, err := m.instanceContext(id, spec, view, overlay)
	if err != nil {
		return render.Input{}, err
	}
	mapping := map[string]render.Mapping{}
	for port, hm := range m.Data.Derived.Mappings(id) {
		mapping[port] = render.Mapping{Addresses: hm.Addresses, Number: hm.Number}
	}
	node, nodeErr := m.nodeMap(spec, view)
	input := render.Input{
		Target:   render.Target{Service: context.Service, Instance: context.Name},
		Defaults: defaults, DefaultsKind: spec.defaults,
		InstanceContext: context, Node: node, NodeError: nodeErr,
		Overlay: overlay, Mapping: mapping,
	}
	m.setNames(&input, spec.node.ID)
	return input, nil
}
