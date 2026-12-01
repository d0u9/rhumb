package engine

import (
	"fmt"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/render"
	"github.com/d0u9/rhumb/resolve"
	"github.com/d0u9/rhumb/secretstore"
)

// reachSpec is the resolved connection and the credential it is allowed to read.
type reachSpec struct {
	hop, terminal     resolve.Hop
	address           string
	number            int
	publish           bool
	route, link       string
	account           string
	credential        *secretstore.Path
	wants             confgen.UpstreamDecls
	suppressShared    bool
	context           string
	credentialContext string
}

func (m Renderer) reach(spec reachSpec) (render.Reach, error) {
	out := render.Reach{
		Instance: inventory.LocalName(spec.hop.Instance), Port: spec.hop.Port,
		Address: spec.address, Number: spec.number, Route: spec.route,
		Link: spec.link,
	}
	if spec.publish {
		out.Published = m.Data.Derived.PublishedName(spec.hop.Instance, spec.hop.Port)
	}
	if spec.credential != nil && m.SecretsDir != "" {
		value, err := secretstore.ReadValue(m.SecretsDir, m.storedAt(*spec.credential))
		if err != nil {
			if spec.credentialContext != "" {
				err = fmt.Errorf("%s: %w", spec.credentialContext, err)
			}
			return render.Reach{}, err
		}
		out = out.WithCredential(spec.account, value)
	} else if spec.account != "" {
		out = out.WithCredential(spec.account, "")
	}
	to := m.programByID(spec.terminal.Instance)
	if spec.route != "" && to != nil {
		out.Service = to.Service
	}
	if spec.wants.Wants(confgen.UpstreamShared) && m.SecretsDir != "" && !spec.suppressShared {
		shared, err := m.reachShared(spec.context, spec.terminal)
		if err != nil {
			return render.Reach{}, err
		}
		// An upstream writes an empty list where a dial or link peer writes
		// none, as the map it replaced did.
		if shared == nil && spec.route != "" {
			shared = []string{}
		}
		out.Shared = shared
	}
	if spec.wants.Wants(confgen.UpstreamValues) {
		out.Values = map[string]any{}
		if to != nil && len(to.Values) > 0 {
			out.Values = to.Values
		}
	}
	if spec.terminal.Instance != "" && spec.terminal != spec.hop {
		out.Exit = &render.Exit{Instance: spec.terminal.Instance, Port: spec.terminal.Port}
		if to != nil {
			out.Exit.Number = to.Ports[spec.terminal.Port].Number
			out.Exit.Published = m.Data.Derived.PublishedName(spec.terminal.Instance, spec.terminal.Port)
		}
	}
	return out, nil
}

func (m Renderer) reachShared(context string, hop resolve.Hop) ([]string, error) {
	handed := destinationSelf(m, hop.Instance, hop.Port)
	own, err := secretstore.ReadSelf(m.SecretsDir, m.secretID(hop.Instance))
	if err != nil {
		return nil, err
	}
	var values []string
	for _, ref := range handed {
		v, ok := lookupSelf(own, inventory.ParseSelfRef(ref))
		if !ok {
			return nil, fmt.Errorf("%s needs the shared secrets of %s:%s, and %q is missing", context, hop.Instance, hop.Port, ref)
		}
		values = append(values, v)
	}
	return values, nil
}

// UpstreamFor returns the first outgoing reach, or nil for a terminal instance.
func (m Renderer) UpstreamFor(instance string, wants confgen.UpstreamDecls) (*render.Reach, error) {
	for e := range m.Data.Derived.EdgesFrom(instance) {
		up, err := m.upstreamVia(instance, &e, wants)
		if err != nil {
			return nil, err
		}
		return &up, nil
	}
	return nil, nil
}

// UpstreamsFor returns each route a device profile runs, in route order.
func (m Renderer) UpstreamsFor(instance string, wants confgen.UpstreamDecls) ([]render.Reach, error) {
	var out []render.Reach
	for _, route := range m.routesOf(instance) {
		if e, ok := m.Data.Derived.EdgeOn(route, instance); ok {
			up, err := m.upstreamVia(instance, &e, wants)
			if err != nil {
				return nil, fmt.Errorf("route %s: %w", route, err)
			}
			out = append(out, up)
		}
	}
	return out, nil
}

func (m Renderer) upstreamVia(instance string, edge *derive.Edge, wants confgen.UpstreamDecls) (render.Reach, error) {
	hop := edge.TerminalHop()
	spec := reachSpec{
		hop: edge.To, terminal: hop, address: edge.Address, number: edge.Port,
		publish: edge.Network != "" && edge.Network == m.Data.Inv.Universal,
		route:   edge.Route, link: edge.Link, wants: wants,
		suppressShared: m.Data.Derived.PassesIdentity(instance),
		context:        hop.Instance + ": " + instance,
	}
	if access, ok := m.Data.Derived.UpstreamAccess(*edge); ok {
		spec.account = access.Principal.Name
		spec.credential = reachCredential(hop, access.Principal.Group, access.Principal.Slot)
	}
	return m.reach(spec)
}

func reachCredential(hop resolve.Hop, group, slot string) *secretstore.Path {
	return &secretstore.Path{Instance: hop.Instance, Port: hop.Port, Group: group, Name: slot}
}

func (m Renderer) dialsFor(instance string) (map[string]render.Reach, error) {
	from, fromNode, ok := m.Data.Resolved.Program(instance, resolve.IncludeBroken)
	dials := m.Data.Derived.Dials(instance)
	if !ok || len(dials) == 0 {
		return nil, nil
	}
	out := make(map[string]render.Reach, len(dials))
	for name, hop := range dials {
		to, toNode, ok := m.Data.Resolved.Program(hop.Instance, resolve.IncludeBroken)
		if !ok {
			return nil, fmt.Errorf("%s: dial %q: no instance %q", instance, name, hop.Instance)
		}
		addr, _, err := m.Data.Derived.ResolveAddress(*from, fromNode, *to, toNode)
		if err != nil {
			return nil, fmt.Errorf("%s: dial %q: %w", instance, name, err)
		}
		spec := reachSpec{hop: hop, terminal: hop, address: addr, number: to.Ports[hop.Port].Number, publish: true}
		if access, ok := m.Data.Derived.DialAccess(instance, hop); ok {
			spec.account = access.Principal.Name
			spec.credential = reachCredential(hop, access.Principal.Group, access.Principal.Slot)
		}
		dial, err := m.reach(spec)
		if err != nil {
			return nil, fmt.Errorf("%s: dial %q: %w", instance, name, err)
		}
		out[name] = dial
	}
	return out, nil
}
