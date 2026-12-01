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
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/render"
	"github.com/d0u9/rhumb/resolve"
	"github.com/d0u9/rhumb/secretstore"
	"github.com/d0u9/rhumb/target"
)

// RenderTarget runs the same rendering the export performs for one target:
// its templates and role defaults from the service directory, and its render
// context — node, instance, upstream, principals and own — from the
// inventory's derivation and the secrets root.
//
// It returns one artefact per file the service declares. A program reading
// two files is still one service, and both are rendered from one defaults
// file and one context, so an account table and the configuration naming it
// cannot disagree about what the instance is.
func (m Renderer) RenderTarget(instance string) ([]artefact, error) {
	spec, err := m.sourceFor(instance)
	if err != nil {
		return nil, err
	}
	dir := spec.dir
	defaultsPath := filepath.Join(dir, confgen.DefaultsFilename)
	defaultsBytes, err := os.ReadFile(defaultsPath)
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("reading defaults %s: %w", defaultsPath, err)
	}

	input, err := m.renderInput(instance, spec, defaultsBytes)
	if err != nil {
		return nil, err
	}
	return renderFiles(dir, spec.files, input)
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

	input := render.Input{
		Target:          render.Target{Service: context.Service, Instance: context.Name},
		Defaults:        defaults,
		DefaultsKind:    spec.defaults,
		InstanceContext: context,
		Node:            spec.nodeMap(programTemplate),
		Members:         members,
	}
	m.setNames(&input, spec.nodeID)
	return input, nil
}

func (m Renderer) renderUpstreams(instance string, spec renderSpec) (*render.Reach, []render.Reach, error) {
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

func renderFiles(dir string, files []confgen.File, input render.Input) ([]artefact, error) {
	out := make([]artefact, 0, len(files))
	for _, file := range files {
		if file.Copy != "" {
			// A file of a tree that is not a template is the service's
			// own bytes, which no render reads or changes.
			copied, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(file.Copy)))
			if err != nil {
				return nil, fmt.Errorf("reading %s: %w", filepath.Join(dir, file.Copy), err)
			}
			out = append(out, artefact{Output: file.Output, Bytes: copied, Executable: file.Executable(), Copied: true})
			continue
		}
		templatePath := filepath.Join(dir, file.Template)
		templateBytes, err := os.ReadFile(templatePath)
		if err != nil {
			return nil, fmt.Errorf("reading template %s: %w", templatePath, err)
		}
		input.Template = string(templateBytes)
		rendered, err := render.Render(input)
		if err != nil {
			return nil, err
		}
		out = append(out, artefact{Output: file.Output, Bytes: rendered, Executable: file.Executable()})
	}
	return out, nil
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

func nodeValues(n inventory.Node) map[string]any {
	networks := map[string]any{}
	for name, addr := range n.Networks {
		networks[name] = addr
	}
	out := map[string]any{"id": n.ID, "networks": networks}
	if len(n.Containers) > 0 {
		containers := make([]any, 0, len(n.Containers))
		for _, c := range n.Containers {
			containers = append(containers, containerValues(c, ""))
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
	return out
}

// containerValues is one container network as a template reads it: its
// name and range, and address when the instance holds a fixed one there.
func containerValues(c inventory.ContainerNetwork, address string) map[string]any {
	v := map[string]any{"name": c.Name, "subnet": c.Subnet}
	if c.Gateway != "" {
		v["gateway"] = c.Gateway
	}
	if address != "" {
		v["address"] = address
	}
	return v
}

// principalsFor reads every per-principal port's accounts and secrets for
// instance.
func (m Renderer) principalsFor(instance string) (map[string][]render.Principal, error) {
	var ports inventory.Ports
	if inst := m.programByID(instance); inst != nil {
		ports = inst.Ports
	}
	if len(ports) == 0 {
		return nil, nil
	}

	// A role whose template cannot emit two accounts for one principal
	// declares rotation: disruptive — then a .previous value never becomes
	// a second account. See docs/inventory.md#rotation.
	rotatesInPlace := true
	// A service whose inbound side does not authenticate has no account
	// table and no credential under any of its ports: a grant on one of
	// them implies nothing. Grants still exist — they are who may reach
	// here, which is a separate fact from who holds a secret — so this
	// mirrors the same filter ImpliedSecrets applies, rather than
	// asking the secrets tree for files nothing ever generates. A web
	// service behind a reverse proxy is the case: the proxy holds a grant
	// on its port and no credential for it.
	//
	// Whether a port authenticates is the port's: a link's to port answers
	// from link.to, so a relay that forwards route traffic unread still
	// holds an account per link dialling it. See docs/links.md.
	var role confgen.Manifest
	known := false
	// A process's member is no target of its own, so its service is read
	// from the instance itself.
	service := ""
	if inst := m.programByID(instance); inst != nil {
		service = inst.Service
	} else if t, err := m.findTarget(instance); err == nil {
		service = t.Service
	}
	if service != "" {
		role, known = m.Data.Manifests[service]
		rotatesInPlace = role.Rotation != confgen.RotationDisruptive
	}
	if !known {
		return nil, nil
	}

	out := map[string][]render.Principal{}
	authenticates := false
	for port := range ports {
		if !derive.PortAuthenticates(role, m.Data.Derived, instance, port) {
			continue
		}
		authenticates = true
		for _, p := range m.Data.Derived.Principals(instance, port) {
			path := AccessPath(derive.Access{Principal: p, Instance: instance, Port: port})
			principal := render.Principal{Name: p.Name}
			// Only a person has a person's two halves. An instance
			// relaying through is its own principal and belongs to
			// nobody, so a template grouping by User skips it rather
			// than filing it under a person who does not exist.
			if p.Kind == derive.PrincipalUser {
				principal.User, principal.Credential = p.Group, p.Slot
			}
			if m.SecretsDir != "" {
				v, err := secretstore.ReadValue(m.SecretsDir, m.storedAt(path))
				if err != nil {
					return nil, err
				}
				principal.Secret = v
			}
			out[port] = append(out[port], principal)

			if m.SecretsDir != "" && rotatesInPlace {
				// A role rendering an account table emits both the current
				// and the previous value as two accounts, so the old
				// credential keeps working until the rotation finishes.
				if v, ok, err := secretstore.ReadPrevious(m.SecretsDir, m.storedAt(path)); err != nil {
					return nil, err
				} else if ok {
					previous := render.Principal{Name: p.Name, Secret: v}
					if p.Kind == derive.PrincipalUser {
						previous.User, previous.Credential = p.Group, p.Slot
					}
					out[port] = append(out[port], previous)
				}
			}
		}
	}
	if !authenticates {
		return nil, nil
	}
	return out, nil
}

// destinationSelf is what instance's port hands to everything granted on
// it, in the order it writes them, or nil when it hands out nothing. See
// docs/inventory.md#a-secret-several-people-hold.
func destinationSelf(m Renderer, instance, port string) []string {
	if p, _, ok := m.Data.Resolved.Program(instance, resolve.SkipBroken); ok {
		return p.Ports[port].Self
	}
	if o, _, ok := m.Data.Resolved.Override(instance, resolve.SkipBroken); ok {
		return o.Ports[port].Self
	}
	return nil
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
	Data       Loaded
	RootPath   string
	SecretsDir string
	// SecretInstance, when set, maps an instance ID to the one its secrets
	// are stored under: a migration preview reads a renamed node's secrets
	// where they are before apply moves them.
	SecretInstance func(string) string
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

// storedAt is where p is stored, after secretInstance.
func (m Renderer) storedAt(p secretstore.Path) secretstore.Path {
	p.Instance = m.secretID(p.Instance)
	return p
}

// secretID is the instance ID whose directory holds instance's secrets.
func (m Renderer) secretID(instance string) string {
	if m.SecretInstance == nil {
		return instance
	}
	return m.SecretInstance(instance)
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
	for e := range m.Data.Derived.HopEdgesFrom(instance) {
		d := render.Downstream{
			Route:     inventory.FlatID(e.Route),
			Instance:  inventory.LocalName(e.To.Instance),
			Port:      e.To.Port,
			Published: m.Data.Derived.PublishedName(e.To.Instance, e.To.Port),
			Address:   e.Address,
			Number:    e.Port,
			Entry:     e.From.Port,
			Link:      e.Link,
		}
		if from := m.programByID(instance); from != nil {
			d.EntryNumber = from.Ports[e.From.Port].Number
		}
		if to := m.programByID(e.To.Instance); to != nil {
			port := to.Ports[e.To.Port]
			d.Title, d.Description = port.Title, port.Description
			proxy := map[string]any{}
			maps.Copy(proxy, m.Data.Manifests[to.Service].Proxy)
			maps.Copy(proxy, port.Proxy)
			d.Proxy = proxy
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
		if published := m.Data.Derived.PublishedName(instance, name); published != "" {
			out[name] = published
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

// deployArtefact is what a deployment's render returns. It is artefact: the
// two were one thing as soon as a service could write several files too.
type deployArtefact = artefact

// deployFor is what a containerised instance writes beside its
// configuration: the file a deployment tool reads, and whatever else has to
// be in place before that tool runs — the step that puts the rendered
// configuration where the runtime expects it being the case this exists for.
// It returns nothing at all for an instance that renders only its
// configuration — a host process, a file written out for a person, or an
// instance of a service holding no deploy/ — so a caller asks without
// checking first.
//
// Every file of one deployment is rendered from one view: the instance's
// own, plus the two things only the model can resolve — the host mapping of
// each port, and the downstreams of a service that fans out — and one
// merged deploy/defaults.yaml, so a script and the compose file beside it
// cannot disagree about what the instance deploys with. No secret reaches
// any of them: the credential is in the file beside them, and a deploy
// template names that file rather than repeating what is in it. See
// docs/export.md#a-second-file-what-deploys-it.
func (m Renderer) deployFor(instance string) ([]deployArtefact, error) {
	t, err := m.findTarget(instance)
	if err != nil {
		return nil, err
	}
	// An export is no program, so it deploys nothing.
	inst := m.programByID(instance)
	if inst == nil || !inst.Containerised() {
		return nil, nil
	}
	deploy, ok := m.Data.Deploys[t.Service]
	if !ok {
		return nil, nil
	}
	if len(deploy.Files) == 0 {
		return nil, fmt.Errorf("%s: service %q deploys nothing: its deploy/confgen.yaml names no file", instance, t.Service)
	}

	dir := filepath.Join(m.RootPath, m.Data.DeployDirs[t.Service])
	defaultsPath := filepath.Join(dir, confgen.DefaultsFilename)
	defaultsBytes, err := os.ReadFile(defaultsPath)
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("reading defaults %s: %w", defaultsPath, err)
	}

	node, _ := m.Data.Resolved.Node(t.Node, resolve.SkipBroken)
	spec := renderSpec{program: inst, node: node, nodeID: t.Node, serviceName: t.Service,
		defaults: deploy.Defaults, fansOut: m.Data.Manifests[t.Service].FansOut()}
	input, err := m.deploymentInput(instance, spec, deployTemplate, defaultsBytes)
	if err != nil {
		return nil, err
	}
	out := make([]deployArtefact, 0, len(deploy.Files))
	for _, file := range deploy.Files {
		templatePath := filepath.Join(dir, file.Template)
		templateBytes, err := os.ReadFile(templatePath)
		if err != nil {
			return nil, fmt.Errorf("reading template %s: %w", templatePath, err)
		}
		input.Template = string(templateBytes)
		rendered, err := render.Render(input)
		if err != nil {
			return nil, err
		}
		out = append(out, deployArtefact{Output: file.Output, Bytes: rendered, Executable: file.Executable()})
	}
	return out, nil
}

// setNames supplies the raw and flattened tables for each network, including
// container networks on node. Rule 33 keeps the two from sharing a key.
func (m Renderer) setNames(in *render.Input, node string) {
	tables, problems := m.Data.Derived.Names()
	containers, containerProblems := m.Data.Derived.ContainerNames(node)
	problems = append(problems, containerProblems...)
	problems = append(problems, m.Data.Inv.HostProblems...)
	if m.Data.Inv.HostsBroken != "" {
		problems = append(problems, m.Data.Inv.HostsBroken)
	}
	if m.Data.Inv.NamesBroken != "" {
		problems = append(problems, m.Data.Inv.NamesBroken)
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
		for _, entry := range m.Data.Derived.Entrances(instance, name) {
			if entry.Name != "" {
				out[name] = append(out[name], entry.Name)
			}
		}
	}
	return out
}
