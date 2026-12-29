// Package render turns one target into rendered bytes: a role's defaults,
// the render context docs/inventory.md#the-render-context pins,
// and the target itself, run through a template. It knows nothing of a
// front end or the filesystem layout — Input carries everything it needs as
// already-decoded values and bytes.
//
// The rules are in docs/export.md#rendering.
package render

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"text/template"

	"gopkg.in/yaml.v3"

	"github.com/d0u9/rhumb/confgen"
)

// Target names what is being rendered, for error messages and for the
// "target" template function.
type Target struct {
	Service  string
	Instance string
}

// String is service/role/instance, as docs/export.md#targets-and-selectors
// writes it.
func (t Target) String() string {
	return t.Service + "/" + t.Instance
}

// Principal is one account a per-principal port grants, with its secret —
// what docs/inventory.md#the-render-context's principals
// datasource holds per entry.
type Principal struct {
	Name   string
	Secret string
	// User is the person this credential belongs to, and Credential which
	// of theirs it is — the two halves Name is built from. A template
	// rendering something per person rather than per credential reads
	// User: a home directory belongs to whoever owns it, and two of their
	// credentials are two ways into one directory rather than two
	// directories. Both are empty for a principal that is not a person's,
	// such as an instance relaying through.
	User       string
	Credential string
	// OriginAlias and OriginService identify the source of an instance grant.
	OriginAlias   string `json:"-"`
	OriginService string `json:"-"`
}

// Grantee is one person holding grants on a port, with every account name
// their credentials produce there. It is the principals datasource grouped
// by holder: a service rendering something per person rather than per
// credential — a home directory, an entry in a name map — needs the group,
// and computing it in a template means building a set by hand.
//
// Principals that belong to nobody, such as an instance relaying through,
// are not grantees and are absent.
type Grantee struct {
	// User is the person, as users.yaml keys them.
	User string
	// Accounts is their account names on this port, in the order the
	// principals datasource holds them.
	Accounts []string
}

// Scope is one place a route's clients come from: its name, empty for a
// top-level route, and the source prefixes it stands for, none when it
// declares none.
type Scope struct {
	Name    string   `json:"name"`
	Subnets []string `json:"subnets"`
}

// PublishedName is one name a port is reached at and the scopes of the
// routes reaching it there.
type PublishedName struct {
	Name   string  `json:"name"`
	Scopes []Scope `json:"scopes"`
}

// Downstream is one hop that follows a fan-out instance: the far end of one
// route through it, resolved the same way an upstream is. A reverse proxy
// renders one site block per Downstream, matching on Published and
// forwarding to Address and Port.
type Downstream struct {
	// Scopes is where the route's clients come from, the primary scope
	// first.
	Scopes []Scope
	// Route is the route this hop belongs to. Downstreams are ordered by
	// it, so a rendered file does not change because a route was added
	// above another.
	Route string
	// Instance and Port name the hop, for a template that wants to label
	// what it forwards to.
	Instance string
	Port     string
	// Published is the name the request arrived at: what tells this
	// downstream from the others sharing the entrance, for an instance that
	// dispatches by name.
	Published string
	Aliases   []string `json:"Aliases,omitempty"`
	// Entry and EntryNumber are the port of this instance that the route
	// came in on: its name, and the number it listens on. They are what
	// tells one downstream from another for an instance that dispatches by
	// port — a relay writes the pair as one endpoint, listening on Entry
	// and sending to Address.
	Entry       string
	EntryNumber int
	// Link names the link this hop's edge rides, when it rides one; Address
	// is then the target's as the link's far end dials it. See
	// docs/links.md#the-render-context.
	Link string
	// Address is the far end, chosen the way every other edge is: loopback
	// when the two ends share a node, otherwise the downstream's address on
	// the first network in preference order that the proxy reaches.
	Address string
	Number  int
	// Title and Description are the downstream port's own, for a page
	// listing what this proxy serves.
	Title       string
	Description string
	// Proxy is what the downstream asks of the proxy in front of it: its
	// service's hints, overridden by its port's.
	Proxy map[string]any
}

// Reach is a port a caller dials and the credentials it uses there.
type Reach struct {
	// Service and Node are what the route's last hop runs and the node it
	// runs on, whatever hops lie before it. Only a Reach over a route has them.
	Route, Service, Node string
	Instance, Port       string
	Address              string
	Number               int
	Published            string
	Link                 string
	Account              string
	secret               string
	Shared               []string
	Values               map[string]any
	// Certificate is the PEM certificate of the program that answers the
	// connection, empty when it holds none. Never its key.
	Certificate string
	Exit        *Exit
}

// WithCredential is r carrying the caller's account at the hop and its
// secret, the only way a Reach gets one.
func (r Reach) WithCredential(account, secret string) Reach {
	r.Account, r.secret = account, secret
	return r
}

// Secret is the caller's secret at the hop. Reading it where the caller
// holds no account is an error, not an empty string: an empty password
// renders a file that looks complete and authenticates nothing.
func (r Reach) Secret() (string, error) {
	if r.Account == "" {
		return "", fmt.Errorf("%s:%s holds no account for this instance: the port does not authenticate per principal, or the caller uses no credential there", r.Instance, r.Port)
	}
	return r.secret, nil
}

// MarshalJSON writes the secret with the other fields, for context dumps.
func (r Reach) MarshalJSON() ([]byte, error) {
	type fields Reach
	return json.Marshal(struct {
		fields
		Secret string
	}{fields(r), r.secret})
}

// Exit is the credential endpoint when it differs from the dialled hop.
type Exit struct {
	Instance, Port, Published string
	Number                    int
}

// Name is one entry of a network's name table.
type Name struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Value  string `json:"value"`
	Source string `json:"source"`
}

// Mapping is where a container runtime publishes one of this instance's
// ports on the machine it runs on: the addresses it binds, and the number,
// which is the port's own on both sides. A deploy.yaml expression reads one as
// `mapping "<port>"` and writes one published port per address. It is
// derived from the model and never written; see
// docs/export.md#where-a-containers-ports-are-published.
type Mapping struct {
	// Addresses is every address this port is published at, in the
	// inventory's network preference order. It is a list because a machine
	// on two networks serves both, and a port reached from its own node
	// and from another needs loopback beside the address that other
	// machine dials.
	Addresses []string
	Number    int
}

// Input is one target's render context, plus the template it renders. Every
// field but Template, Defaults and DefaultsKind corresponds to one of
// docs/inventory.md#the-render-context's datasources; node,
// instance, upstream, own and target are read-only template functions
// returning them.
type Input struct {
	Target Target
	// Item is set only for a file expanded from an each declaration.
	Item map[string]any

	// Template is the role's template text.
	Template string
	// RejectMissingKeys makes missing template map keys execution errors.
	RejectMissingKeys bool
	// Partials is the defines the service shares between its templates,
	// added to Template before it runs. An export and
	// a deploy.yaml expression are given none.
	Partials Partials

	// Defaults is the role's defaults.yaml content. Nil or empty means no
	// defaults.
	Defaults []byte
	// DefaultsKind is confgen.DefaultsDocument or confgen.DefaultsElement,
	// and decides how Defaults and Instance combine. See
	// docs/export.md#two-kinds-of-defaults.
	DefaultsKind string

	InstanceContext
	// Node is the node this instance runs on: id, networks. Nil for an
	// unmanaged user's derived instance, who has no node.
	Node map[string]any
	// NodeError is reported only when a template reads node.
	NodeError error
	// Names is every network's name table, by network, read with
	// names "<network>".
	Names map[string][]Name
	// NamesError is reported only when a template reads names or flatnames.
	NamesError error
	// FlatNames and FlatNamesError are the precomputed results for each
	// network. A flattening error is reported only when requested.
	FlatNames      map[string][]Name
	FlatNamesError map[string]error
	// Members is, for a process, each instance it runs, in ID order, with
	// what that instance would have been given on its own. Empty for every
	// other instance. See docs/inventory.md#processes.
	Members []Member
	// Overlay is what lays over Defaults for a document render, when it is
	// not the instance's own values: a deploy.yaml expression sees the
	// instance's `deploy` mapping instead, key by key, exactly as values
	// lays over the service's own defaults. Nil means values, which is
	// every other render — so an empty, non-nil map is how a deploy render
	// of an instance that writes no `deploy` says the defaults stand alone.
	Overlay map[string]any
	// Mapping is this instance's ports' host mappings, by port. It is what
	// a deploy.yaml describes, and it is absent from every other
	// render: a configuration file describes what the program listens on
	// inside its own namespace, which is what Instance already says.
	Mapping map[string]Mapping
}

// InstanceContext is the data available both to a target and to a process member.
type InstanceContext struct {
	Name    string
	Service string
	// Instance is the render context's instance datasource: id, service,
	// role, ports, bind. It is also what Defaults merges with or hands to
	// the template.
	Instance map[string]any
	// Upstream is the next hop, resolved: address, port, the account name
	// this instance connects as, and its secret. When this target's own
	// manifest declares it needs them, it also holds the secrets that hop's
	// port hands to everything granted on it, in that port's order, as
	// shared, and that hop's instance's own values as values. A value
	// crosses between instances because the program dialling says it needs
	// it, never because the one listening publishes it, so each of the two
	// is absent from every target that did not ask. Nil for a terminal
	// instance.
	Upstream *Reach
	// Upstreams is every upstream of a program that is one process over
	// several routes — a device profile that runs it — each as Upstream
	// holds one, with its route and the service it authenticates against.
	// Upstream is set too when there is exactly one; with more, asking for
	// upstream is an error naming them, since the program takes one.
	Upstreams []Reach
	// Downstreams is the render context's downstreams datasource: for an
	// instance whose service declares downstreams: many, the hop that
	// follows it in each route through it, resolved. Empty for every other
	// instance, so a template that asks and was not meant to fan out
	// renders nothing rather than something wrong.
	Downstreams []Downstream
	// Published is this instance's own ports' published names, by port. A
	// service behind a proxy renders the same string the proxy matches on —
	// Vaultwarden's DOMAIN is the case it exists for — so the name has to
	// reach both, and a port without one is absent. It is its own field
	// rather than a key inside Instance's ports so that a template reads it
	// the way it reads an account table, with published "<port>".
	Published map[string]string
	// PublishedNames is every name each port is published at, for a proxy
	// answering to its own sites; read with publishedNames "<port>".
	PublishedNames map[string][]string
	// Listen is the addresses the program itself listens at, by port, read with
	// listen "<port>". Where a container runtime publishes a port is Input's
	// Mapping.
	Listen map[string][]string
	// Dials is this instance's `dials`, resolved, by the caller's name for
	// each. A template reads one with dial "<name>".
	Dials map[string]Reach
	// Links is every link this instance ends, by name, read with links or
	// link "<name>". Empty for an instance ending none.
	Links []Link
	// Principals is every port with auth: per-principal, each to the
	// accounts and secrets of everything holding a grant on it.
	Principals map[string][]Principal
	// Self is the instance's own secrets, mirroring the tree under
	// <instance>/self/: a string where the name is one file, a map where it
	// is a set, a record of fields, or both. It is what the secret template
	// function reads from.
	Self map[string]any
}

// Render runs Template over Input and returns the rendered bytes. Every
// error — a template that will not parse or execute, a missing secret — is
// wrapped with Input.Target so a failure among many targets names which one
// it was.
func Render(in Input) ([]byte, error) {
	out, err := render(in)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", in.Target, err)
	}
	return out, nil
}

func render(in Input) ([]byte, error) {
	defaults, err := DecodeDefaults(in.Defaults)
	if err != nil {
		return nil, err
	}

	instance := in.Instance
	if instance == nil {
		instance = map[string]any{}
	}

	var root map[string]any
	switch in.DefaultsKind {
	case confgen.DefaultsDocument:
		// The instance's own values win over the whole document. It is
		// values that merge, not the instance map: an instance's other keys
		// are what rhumb itself needs — id, service, bind, ports — and are
		// reached through the instance function, so merging them would put
		// them in the document under names a service never declared, and
		// would leave the keys a service does declare unreachable, because
		// values is the only place a node file may write them.
		values, _ := instance["values"].(map[string]any)
		if in.Overlay != nil {
			values = in.Overlay
		}
		root = mergeInto(values, defaults)
	case confgen.DefaultsElement:
		// The defaults are one entry of a list, and it is for the template to
		// apply to each entry of whichever list that is — see the open
		// question in docs/export.md#open-questions. The instance
		// reaches the template unmerged, and defaults() hands over the raw
		// defaults.
		root = instance
	default:
		return nil, fmt.Errorf("unknown defaults kind %q", in.DefaultsKind)
	}

	tmpl := newTemplate(in.Target.String(), defaults, in)
	if in.RejectMissingKeys {
		tmpl.Option("missingkey=error")
	}
	if err := parseWith(tmpl, in.Template, in.Partials); err != nil {
		return nil, fmt.Errorf("parsing template: %w", err)
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, root); err != nil {
		return nil, fmt.Errorf("rendering: %w", err)
	}
	return buf.Bytes(), nil
}

// newTemplate is the one way a template is made: every template function,
// and include bound to the template itself, so it reaches the template's own
// defines and every partial added to it.
func newTemplate(name string, defaults map[string]any, in Input) *template.Template {
	t := template.New(name).Funcs(funcs(defaults, in))
	return t.Funcs(template.FuncMap{"include": includeFunc(t)})
}

// CheckExpression returns why text will not parse as a template, or nil.
func CheckExpression(text string) error {
	_, err := newTemplate("expression", nil, Input{}).Parse(text)
	return err
}

// parseWith parses text into t and adds p's defines, refusing a define of
// t's own that a partial also declares: text/template would let one replace
// the other without a word.
func parseWith(t *template.Template, text string, p Partials) error {
	if _, err := t.Parse(text); err != nil {
		return err
	}
	for _, d := range t.Templates() {
		if file, ok := p.files[d.Name()]; ok {
			return fmt.Errorf("define %q is also in %s", d.Name(), file)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(p.trees)) {
		if _, err := t.AddParseTree(name, p.trees[name]); err != nil {
			return err
		}
	}
	return nil
}

// DecodeDefaults parses the mapping returned by the defaults template
// function. Empty data means an empty mapping.
func DecodeDefaults(data []byte) (map[string]any, error) {
	if len(data) == 0 {
		return map[string]any{}, nil
	}
	var m map[string]any
	if err := yaml.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parsing defaults: %w", err)
	}
	if m == nil {
		return nil, fmt.Errorf("defaults: not a mapping")
	}
	return m, nil
}

// DeployValues is the document a deploy.yaml is read against: its
// defaults with the instance's `deploy` laid over them, the same merge
// Render performs for a document render.
func DeployValues(defaults []byte, overlay map[string]any) (map[string]any, error) {
	d, err := DecodeDefaults(defaults)
	if err != nil {
		return nil, err
	}
	return mergeInto(overlay, d), nil
}

// Link is one link an instance ends, from that end's side. See
// docs/links.md#the-render-context.
type Link struct {
	Name string
	// End is "from" or "to": which end this instance is.
	End string
	// Peer is the other end.
	Peer Reach
	// Carries is every mapping riding the link, the same list at both ends,
	// in key order.
	Carries []LinkMapping
}

// LinkMapping is one entrance and target that route traffic crosses a link
// between. Key is stable, for a name a template generates.
type LinkMapping struct {
	Key      string
	Entrance LinkEndpoint
	Target   LinkEndpoint
	// Routes is every route using this mapping, flattened as Route is.
	Routes []string
}

// LinkEndpoint is one end of a LinkMapping. Address is set on the target
// only: the address the link's far end dials it at. Published is the
// entrance's name, for an entrance dispatching by name.
type LinkEndpoint struct {
	Instance  string
	Port      string
	Number    int
	Protocol  string
	Address   string
	Published string
}

// Member is one instance a process runs, as a template for the process reads
// it with members. Each field is what the instance's own render would carry.
type Member = InstanceContext

// Missing reports a shared site with no bound destination.
func (d Downstream) Missing() bool { return d.Instance == "" }
