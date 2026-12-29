package engine

import (
	"errors"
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
	hop, terminal resolve.Hop
	// answers is the hop whose certificate the caller meets.
	answers        resolve.Hop
	address        string
	number         int
	published      string
	route, link    string
	account        string
	credential     *secretstore.Path
	wants          confgen.UpstreamDecls
	suppressShared bool
	context        string
}

func (m Renderer) reach(spec reachSpec) (render.Reach, error) {
	out := render.Reach{
		Instance: inventory.LocalName(spec.hop.Instance), Port: spec.hop.Port,
		Address: spec.address, Number: spec.number, Route: spec.route,
		Link: spec.link, Published: spec.published,
	}
	if spec.credential != nil && m.Secrets != nil {
		value, err := m.Secrets.Value(*spec.credential)
		if err != nil {
			if spec.context != "" {
				err = fmt.Errorf("%s: %w", spec.context, err)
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
	if spec.wants.Wants(confgen.UpstreamShared) && m.Secrets != nil && !spec.suppressShared {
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
	if spec.wants.Wants(confgen.UpstreamCertificate) && m.Secrets != nil {
		certificate, err := m.reachCertificate(spec)
		if err != nil {
			return render.Reach{}, err
		}
		out.Certificate = certificate
	}
	if spec.terminal.Instance != "" && spec.terminal != spec.hop {
		out.Exit = &render.Exit{Instance: spec.terminal.Instance, Port: spec.terminal.Port}
		if to != nil {
			out.Exit.Number = to.Ports[spec.terminal.Port].Number
			out.Exit.Published = m.Data.Derived.RouteNameAt(spec.route, spec.terminal)
		}
	}
	return out, nil
}

func (m Renderer) reachShared(context string, hop resolve.Hop) ([]string, error) {
	handed := m.Data.Resolved.PortSelf(hop.Instance, hop.Port)
	own, err := m.Secrets.Self(hop.Instance)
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

// reachCertificate is the certificate of the instance that answers, or empty
// when it holds none and the caller's declaration allows that.
func (m Renderer) reachCertificate(spec reachSpec) (string, error) {
	held := m.Data.Derived.Certificates(spec.answers.Instance)
	switch {
	case len(held) == 0 && spec.wants[confgen.UpstreamCertificate].Optional:
		return "", nil
	case len(held) != 1:
		return "", fmt.Errorf("%s needs the certificate of %s, which holds %d", spec.context, spec.answers.Instance, len(held))
	}
	value, err := m.Secrets.Value(secretstore.Path{
		Instance: spec.answers.Instance, Port: secretstore.SelfPort,
		Name: held[0].Name, Key: held[0].Key, Field: confgen.CertificateCert,
	})
	if err != nil {
		return "", fmt.Errorf("%s: %w", spec.context, err)
	}
	return value, nil
}

// UpstreamsFor returns each route a device profile or origin uses, in route order.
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
	hop := edge.Terminal
	spec := reachSpec{
		hop: edge.To, terminal: hop, answers: m.Data.Derived.ConnectionEnd(*edge), address: edge.Address, number: edge.Port,
		published: m.Data.Derived.PublishedOn(edge.Route, edge.To, edge.Network),
		route:     edge.Route, link: edge.Link, wants: wants,
		suppressShared: m.Data.Derived.PassesIdentityOn(*edge),
		context:        hop.Instance + ": " + instance,
	}
	if access, ok := m.Data.Derived.UpstreamAccess(*edge); ok {
		spec.account = access.Principal.Name
		spec.credential = new(AccessPath(access))
	}
	return m.reach(spec)
}

// AccessPath is where access's secret is filed. It is the one place an
// access becomes a secret path.
func AccessPath(a derive.Access) secretstore.Path {
	return secretstore.Path{Instance: a.Instance, Port: a.Port, Group: a.Principal.Group, Name: a.Principal.Slot}
}

// PrincipalAt is the principal whose credential AccessPath files at p, if
// any: the inverse of AccessPath over model's grants.
func PrincipalAt(model *derive.Model, p secretstore.Path) (derive.Principal, bool) {
	for _, principal := range model.Principals(p.Instance, p.Port) {
		if AccessPath(derive.Access{Instance: p.Instance, Port: p.Port, Principal: principal}) == p {
			return principal, true
		}
	}
	return derive.Principal{}, false
}

func (m Renderer) dialsFor(instance string) (map[string]render.Reach, error) {
	from, fromNode, ok := m.Data.Resolved.Program(instance, resolve.IncludeBroken)
	if problem := m.Data.Resolved.FirstDialProblem(instance); problem.Message != "" {
		return nil, errors.New(problem.Message)
	}
	dials := m.Data.Derived.Dials(instance)
	if !ok || len(dials) == 0 {
		return nil, nil
	}
	out := make(map[string]render.Reach, len(dials))
	manifest := m.Data.Manifests[from.Service]
	for name, hop := range dials {
		to, toNode, ok := m.Data.Resolved.Program(hop.Instance, resolve.IncludeBroken)
		if !ok {
			return nil, fmt.Errorf("%s: dial %q: no instance %q", instance, name, hop.Instance)
		}
		addr, _, err := m.Data.Derived.ResolveAddress(*from, fromNode, *to, toNode)
		if err != nil {
			return nil, fmt.Errorf("%s: dial %q: %w", instance, name, err)
		}
		// A dial names its hop by its published name whatever network it
		// crosses: it reaches a service, not a route's next hop.
		spec := reachSpec{hop: hop, terminal: hop, address: addr, number: to.Ports[hop.Port].Number,
			published: m.Data.Derived.PublishedName(hop.Instance, hop.Port), wants: manifest.Dials[name].Wants}
		if access, ok := m.Data.Derived.DialAccess(instance, name, hop); ok {
			spec.account = access.Principal.Name
			spec.credential = new(AccessPath(access))
		}
		dial, err := m.reach(spec)
		if err != nil {
			return nil, fmt.Errorf("%s: dial %q: %w", instance, name, err)
		}
		out[name] = dial
	}
	return out, nil
}
