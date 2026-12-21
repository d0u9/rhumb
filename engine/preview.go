package engine

import (
	"cmp"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/diag"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/render"
	"github.com/d0u9/rhumb/resolve"
	"github.com/d0u9/rhumb/target"
)

// RenderTarget runs the same rendering the export performs for one target:
// its templates and role defaults from the service directory, and its render
// context — node, instance, upstream, principals and own — from the
// inventory's derivation and the secrets root.
//
// It returns one artefact per output the target renders. A program reading
// two files is still one service, and both are rendered from one defaults
// file and one context, so an account table and the configuration naming it
// cannot disagree about what the instance is.
func (m Renderer) RenderTarget(instance string) ([]artefact, error) {
	t, err := m.findTarget(instance)
	if err != nil {
		return nil, err
	}
	plan, err := m.planConfig(instance, t)
	if err != nil {
		return nil, err
	}
	if err := checkPlanOutputs(instance, plan); err != nil {
		return nil, err
	}
	return m.renderConfig(instance, plan)
}

func (m Renderer) renderConfig(instance string, plan renderPlan) ([]artefact, error) {
	defaults, err := readDefaults(filepath.Join(m.RootPath, plan.spec.dir), false)
	if err != nil {
		return nil, err
	}
	input, err := m.renderInput(instance, plan.spec, defaults)
	if err != nil {
		return nil, err
	}
	return m.renderFiles(plan, input)
}

func readDefaults(dir string, required bool) ([]byte, error) {
	path := filepath.Join(dir, confgen.DefaultsFilename)
	data, err := os.ReadFile(path)
	if err != nil && (required || !os.IsNotExist(err)) {
		return nil, fmt.Errorf("reading defaults %s: %w", path, err)
	}
	return data, nil
}

func (m Renderer) renderInput(instance string, spec renderSpec, defaults []byte) (render.Input, error) {
	context, err := m.instanceContext(instance, spec, programTemplate, nil)
	if err != nil {
		return render.Input{}, err
	}

	var members []render.Member
	if proc, _, ok := m.Data.Resolved.Process(instance, resolve.IncludeBroken); ok {
		for _, id := range proc.Members {
			mb, err := m.memberFor(id)
			if err != nil {
				return render.Input{}, err
			}
			members = append(members, mb)
		}
	}

	node, nodeErr := m.nodeMap(spec, programTemplate)
	input := render.Input{
		Target:          render.Target{Service: context.Service, Instance: context.Name},
		Defaults:        defaults,
		DefaultsKind:    spec.defaults,
		InstanceContext: context,
		Node:            node, NodeError: nodeErr,
		Members:  members,
		Partials: spec.partials,
	}
	m.setNames(&input, spec.node.ID)
	return input, nil
}

func (m Renderer) renderUpstreams(instance string, spec renderSpec) (*render.Reach, []render.Reach, error) {
	if reach, ok := m.Data.valueUpstreams[instance]; ok {
		return &reach, nil, nil
	}
	// A fan-out instance has one successor per route, so there is no single
	// upstream to resolve: picking one of them would be arbitrary, and the
	// template reads downstreams instead.
	var err error
	var upstream *render.Reach
	var upstreams []render.Reach
	startsRoute := m.Data.Resolved.StartsRoute(instance)
	switch {
	case spec.fansOut && !startsRoute:
	case startsRoute || spec.service && m.programByID(instance) == nil:
		// An origin or device profile may use several routes from one program.
		upstreams, err = m.UpstreamsFor(instance, spec.wants)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", instance, err)
		}
		if len(upstreams) == 0 && !startsRoute {
			return nil, nil, fmt.Errorf("%s: no route is left to render it with", instance)
		}
		if len(upstreams) == 1 {
			upstream = &upstreams[0]
		}
	default:
		for edge := range m.Data.Derived.EdgesFrom(instance) {
			reach, err := m.upstreamVia(instance, &edge, spec.wants)
			if err != nil {
				return nil, nil, err
			}
			return &reach, nil, nil
		}
	}
	return upstream, upstreams, nil
}

func (m Renderer) renderFiles(plan renderPlan, input render.Input) ([]artefact, error) {
	out := make([]artefact, 0, len(plan.outputs))
	for _, file := range plan.outputs {
		a, err := m.renderFile(plan.spec, input, file)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

func (m Renderer) renderFile(spec renderSpec, input render.Input, file fileRender) (artefact, error) {
	a := artefact{Output: file.Output, Executable: file.Executable(), Copied: file.Copy != ""}
	if a.Copied {
		name := templatePath(spec.dir, file.Copy)
		copied, err := os.ReadFile(filepath.Join(m.RootPath, name))
		if err != nil {
			return artefact{}, fmt.Errorf("reading %s: %s", name, diag.ReadFailure(err))
		}
		a.Bytes = copied
		return a, nil
	}

	text, err := m.Data.template(spec.serviceName, templatePath(spec.dir, file.Template))
	if err != nil {
		return artefact{}, err
	}
	input.Template = text
	input.Item = file.item
	a.Bytes, err = render.Render(input)
	return a, err
}

// findTarget locates instance among the tree's targets.
func (m Renderer) findTarget(instance string) (targetRef, error) {
	for _, t := range target.List(m.Data.Resolved, m.Data.Derived) {
		if t.Instance != instance {
			continue
		}
		if t.Broken != "" {
			return targetRef{}, fmt.Errorf("%s: %s", instance, t.Broken)
		}
		// An unmanaged user has no node, and their bundle is named for
		// them instead — see docs/export.md#what-is-written.
		node := t.Node
		if node == "" {
			node = t.User
		}
		return targetRef{Node: node, Service: t.Service, Export: t.Export}, nil
	}
	return targetRef{}, fmt.Errorf("%s: not found", instance)
}

type targetRef struct {
	Node    string
	Service string
	Export  string
}

func (m Renderer) nodeAlias(n inventory.Node) string {
	if host, ok := m.Data.Inv.Host(n.Host); ok {
		return host.Alias
	}
	return ""
}

func (m Renderer) nodeValues(n inventory.Node) (map[string]any, error) {
	networks := map[string]any{}
	for _, name := range slices.Sorted(maps.Keys(n.Networks)) {
		addr := n.Networks[name]
		network := m.Data.Inv.Network(name)
		if _, err := network.Prefix(); err != nil {
			return nil, err
		}
		networks[name] = networkValues(network.Subnet, network.Gateway, addr)
	}
	out := map[string]any{"id": n.ID, "networks": networks}
	if alias := m.nodeAlias(n); alias != "" {
		out["alias"] = alias
	}
	if len(n.Containers) > 0 {
		containers := make([]any, 0, len(n.Containers))
		for _, c := range n.Containers {
			values := containerValues(c, "")
			if router, ok := m.Data.Resolved.ContainerRouter(n.ID, c.Name); ok {
				values["router"] = map[string]any{"id": router.ID, "address": router.Address}
			}
			containers = append(containers, values)
		}
		out["containers"] = containers
	}
	if len(n.Accounts) > 0 {
		accounts := map[string]any{}
		for name, a := range n.Accounts {
			gid, group := a.GID, a.Group
			if gid == 0 {
				gid = a.UID
			}
			if group == "" {
				group = name
			}
			accounts[name] = map[string]any{"name": name, "uid": a.UID, "gid": gid, "group": group}
		}
		out["accounts"] = accounts
	}
	return out, nil
}

// containerValues is one container network as a template reads it: its
// name and range, and address when the instance holds a fixed one there.
func containerValues(c inventory.ContainerNetwork, address string) map[string]any {
	v := networkValues(c.Subnet, c.Gateway, address)
	v["name"] = c.Name
	return v
}

func networkValues(subnet, gateway, address string) map[string]any {
	v := map[string]any{}
	if subnet != "" {
		v["subnet"] = subnet
	}
	if gateway != "" {
		v["gateway"] = gateway
	}
	if address != "" {
		v["address"] = address
	}
	return v
}

// principalsFor reads every per-principal port's accounts and secrets for
// instance.
func (m Renderer) principalsFor(instance string) (map[string][]render.Principal, error) {
	// A process's member is no target of its own, so its service is read
	// from the instance itself.
	inst := m.programByID(instance)
	if inst == nil || len(inst.Ports) == 0 {
		return nil, nil
	}
	service := inst.Service
	role, known := m.Data.Manifests[service]
	if service == "" || !known {
		return nil, nil
	}

	// This is the same authentication filter ImpliedSecrets applies. In
	// particular, a link's to port can authenticate even when the service
	// forwards route traffic unread.
	var out map[string][]render.Principal
	for port := range inst.Ports {
		if !m.Data.Derived.PortAuthenticates(instance, port) {
			continue
		}
		if out == nil {
			out = map[string][]render.Principal{}
		}
		principals, err := m.portPrincipals(instance, port, role.Rotation != confgen.RotationDisruptive)
		if err != nil {
			return nil, err
		}
		if len(principals) > 0 {
			out[port] = principals
		}
	}
	return out, nil
}

func (m Renderer) portPrincipals(instance, port string, rotatesInPlace bool) ([]render.Principal, error) {
	var out []render.Principal
	for _, p := range m.Data.Derived.Principals(instance, port) {
		principal := render.Principal{Name: p.Name}
		// An instance relaying through is its own principal and belongs
		// to nobody. A template grouping by User skips it.
		if p.Kind == derive.PrincipalUser {
			principal.User, principal.Credential = p.Group, p.Slot
		} else if origin, node, ok := m.Data.Resolved.Program(p.ID, resolve.IncludeBroken); ok {
			principal.OriginAlias, principal.OriginService = m.nodeAlias(node), origin.Service
		}
		if m.Secrets == nil {
			out = append(out, principal)
			continue
		}
		path := AccessPath(derive.Access{Principal: p, Instance: instance, Port: port})
		value, err := m.Secrets.Value(path)
		if err != nil {
			return nil, err
		}
		principal.Secret = value
		out = append(out, principal)

		// Non-disruptive rotation emits the previous value as a second
		// account, so old credentials still work during the rotation.
		if rotatesInPlace {
			if value, ok, err := m.Secrets.Previous(path); err != nil {
				return nil, err
			} else if ok {
				principal.Secret = value
				out = append(out, principal)
			}
		}
	}
	return out, nil
}

// lookupSelf reads one reference out of the nested self datasource. A
// reference never names a field: half a credential is not a thing to hand
// over, so a name with fields is not found here.
func lookupSelf(self map[string]any, ref inventory.SelfRef) (string, bool) {
	switch v := self[ref.Name].(type) {
	case string:
		return v, ref.Key == ""
	case map[string]any:
		if ref.Key == "" {
			return "", false
		}
		s, ok := v[ref.Key].(string)
		return s, ok
	}
	return "", false
}

// Renderer is everything rendering one target needs and nothing else: the
// loaded inventory, the root its templates sit under, and the secrets store.
// It is deliberately not a TUI model — the same rendering serves the inspect
// page and `rhumb export` on the command line, and only one of those has a
// cursor.
type Renderer struct {
	Data     Loaded
	RootPath string
	// Secrets is nil when rendering without secret values.
	Secrets SecretSource
	// Routes, when it holds an instance, narrows the routes that
	// instance is rendered with: a profile's program over only some of the
	// routes it may take, this time. Unset renders every route.
	Routes map[string][]string
}

// routesOf is the routes a derived instance is rendered with: its own,
// narrowed by m.Routes.
func (m Renderer) routesOf(instance string) []string {
	if ci, ok := m.Data.Derived.ExportInstance(instance); ok {
		only, narrowed := m.Routes[instance]
		if !narrowed {
			return ci.Routes
		}
		var out []string
		for _, r := range ci.Routes {
			if slices.Contains(only, r) {
				out = append(out, r)
			}
		}
		return out
	}
	// An authored instance that starts a route uses every route it dials
	// on, the ones it originates and any it is a listening hop of.
	var routes []string
	for e := range m.Data.Derived.EdgesFrom(instance) {
		routes = append(routes, e.Route)
	}
	slices.Sort(routes)
	return slices.Compact(routes)
}

// downstreamsFor is the hop that follows this instance in each route through
// it, resolved: what a reverse proxy renders one site block from. It is empty
// unless the service declared that it fans out, so a template that asks and
// was not meant to renders nothing rather than another instance's business.
//
// Ordered by route name, so a rendered file does not change because a route
// was added above another.
func (m Renderer) downstreamsFor(instance string, fansOut bool) []render.Downstream {
	if !fansOut {
		return nil
	}
	var out []render.Downstream
	for _, e := range m.Data.Derived.ProxyDownstreams(instance) {
		d := render.Downstream{
			Scopes:    renderScopes(e.Scopes),
			Route:     inventory.FlatID(e.Route),
			Instance:  inventory.LocalName(e.To.Instance),
			Port:      e.To.Port,
			Published: m.Data.Derived.RouteNameAt(e.Route, e.SiteTo),
			Aliases:   m.Data.Derived.RouteDispatchAliases(e.Route, e.SiteFrom, e.SiteTo),
			Address:   e.Address,
			Number:    e.Port,
			Entry:     e.From.Port,
			Link:      e.Link,
		}
		if from := m.programByID(instance); from != nil {
			d.EntryNumber = from.Ports[e.From.Port].Number
		}
		if to := m.programByID(e.SiteTo.Instance); to != nil {
			port := to.Ports[e.SiteTo.Port]
			d.Title, d.Description = port.Title, port.Description
			d.Proxy = m.Data.Derived.ProxyOptions(e.SiteTo)
		}
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b render.Downstream) int { return cmp.Compare(a.Route, b.Route) })
	return out
}

// publishedFor is this instance's own ports' published names. The service
// behind a proxy renders the same string the proxy matches on — Vaultwarden's
// DOMAIN is the case it exists for — so both sides read one value.
func (m Renderer) publishedFor(instance string) map[string]string {
	inst := m.programByID(instance)
	if inst == nil {
		return nil
	}
	out := map[string]string{}
	for name := range inst.Ports {
		if nameAt := m.Data.Derived.PublicName(instance, name); nameAt != "" {
			out[name] = nameAt
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// programByID reads runtime facts for rendering, retaining broken nodes
// for diagnostic callers. An override can supply its pinned render values.
func (m Renderer) programByID(id string) *inventory.Program {
	if p, _, ok := m.Data.Resolved.Program(id, resolve.IncludeBroken); ok {
		return p
	}
	if o, _, ok := m.Data.Resolved.Override(id, resolve.IncludeBroken); ok {
		p := o.Pinned()
		return &p
	}
	return nil
}

// artefact is one file a render writes: the rendered bytes, the name they
// are written under, and whether the name says it is a script. A service, an
// export and a deployment all produce these, so what publishes them does not
// have to know which of the three it is holding.
type artefact struct {
	Output     string
	Bytes      []byte
	Executable bool
	// Copied is set for a file copied byte for byte rather than rendered,
	// which nothing reformats.
	Copied bool
}

// renderDeployment is what a containerised instance writes beside its
// configuration: the file a deployment tool reads, and whatever else has to
// be in place before that tool runs — the step that puts the rendered
// configuration where the runtime expects it being the case this exists for.
// It renders nothing for a plan with no outputs: a host process, a file
// written out for a person, or an instance of a service holding no deploy/.
//
// Every file of one deployment is rendered from one view: the instance's
// own, plus the two things only the model can resolve — the host mapping of
// each port, and the downstreams of a service that fans out — and one
// merged deploy/defaults.yaml, so a script and the compose file beside it
// cannot disagree about what the instance deploys with. No secret reaches
// any of them: the credential is in the file beside them, and a deploy
// template names that file rather than repeating what is in it. See
// docs/export.md#a-second-file-what-deploys-it.
func (m Renderer) renderDeployment(plan renderPlan) ([]artefact, error) {
	if len(plan.outputs) == 0 {
		return nil, nil
	}
	spec := plan.spec
	defaults, err := readDefaults(filepath.Join(m.RootPath, spec.dir), false)
	if err != nil {
		return nil, err
	}
	input, err := m.deploymentInput(spec, deployTemplate, defaults)
	if err != nil {
		return nil, err
	}
	return m.renderFiles(plan, input)
}

// setNames supplies the raw and flattened tables for each network, including
// container networks on node. Rule 33 keeps the two from sharing a key.
// ponytail: recomputed per rendered target, O(targets × names); cache per
// node in Loaded if a root grows large enough to notice.
func (m Renderer) setNames(in *render.Input, node string) {
	tables, problems := m.Data.Derived.Names()
	containers, containerProblems := m.Data.Derived.ContainerNames(node)
	problems = append(problems, containerProblems...)
	problems = append(problems, m.Data.Inv.NameProblems()...)
	for _, p := range m.Data.Resolved.HostProblems() {
		problems = append(problems, p.Message)
	}
	if len(problems) > 0 {
		slices.Sort(problems)
		in.NamesError = fmt.Errorf("invalid DNS inventory: %s", strings.Join(problems, "; "))
		return
	}

	for network, records := range containers {
		tables[network] = append(tables[network], records...)
	}
	in.Names = make(map[string][]render.Name, len(tables))
	in.FlatNames = make(map[string][]render.Name, len(tables))
	in.FlatNamesError = map[string]error{}
	for network, records := range tables {
		in.Names[network] = renderNames(records)
		flat, issues := derive.FlattenNames(records)
		if len(issues) > 0 {
			in.FlatNamesError[network] = fmt.Errorf("flatnames %q: %s", network, strings.Join(issues, "; "))
			continue
		}
		in.FlatNames[network] = renderNames(flat)
	}
}

func renderNames(records []derive.Name) []render.Name {
	if records == nil {
		return nil
	}
	out := make([]render.Name, len(records))
	for i, record := range records {
		out[i] = render.Name{Name: record.Name, Type: record.Type, Value: record.Value, Source: record.Source}
	}
	return out
}

// publishedNamesFor is every name each of this instance's ports is
// published at.
func (m Renderer) publishedNamesFor(instance string) map[string][]string {
	inst := m.programByID(instance)
	if inst == nil {
		return nil
	}
	out := map[string][]string{}
	for name := range inst.Ports {
		if names := m.Data.Derived.PublicNames(instance, name); len(names) > 0 {
			out[name] = names
		}
	}
	return out
}
