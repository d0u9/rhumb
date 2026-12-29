// Package inventory reads a generator root's inventory: nodes/*.yaml,
// users.yaml, routes.yaml, links.yaml and networks.yaml, parsed into one
// model. It only
// parses and resolves explicit host references, without route/service derivation.
// A file that will not parse is
// listed with its error rather than dropped, as confgen already does for a
// broken manifest.
//
// The model is docs/inventory.md.
package inventory

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/d0u9/rhumb/diag"
	"github.com/d0u9/rhumb/internal/limits"
	"github.com/d0u9/rhumb/internal/logging"
	"github.com/d0u9/rhumb/internal/platform"
)

// NodesDir is the generator root's subdirectory holding one file per node.
const NodesDir = "nodes"

// The generator root's optional top-level inventory files.
const (
	UsersFilename    = "users.yaml"
	RoutesFilename   = "routes.yaml"
	LinksFilename    = "links.yaml"
	NetworksFilename = "networks.yaml"
	HostsFilename    = "hosts.yaml"
	NamesFilename    = "names.yaml"
	NamingFilename   = "naming.yaml"
)

// TableFiles are the top-level inventory files, each one table every stage
// may read from. Unlike a node file, none of them can be set aside on its
// own when it will not parse.
var TableFiles = []string{UsersFilename, RoutesFilename, NetworksFilename, HostsFilename, NamesFilename, NamingFilename, LinksFilename}

// DevicesNone is the one value a user's `devices` key may take: this person
// has no node file in this inventory, and that is deliberate. It says only
// that, so it exists to tell a person with no devices apart from one whose
// device files were misplaced, which otherwise look identical. It decides
// nothing: a credential no device names is carried by the person whether or
// not this is written, and writing it beside a device file is a contradiction
// validate reports.
const DevicesNone = "none"

// DefaultCredential is the credential a person has when they declare none,
// and the one a device uses when it names none. A name like any other: it is
// written out in secret paths, in account names and in the picture, and it
// is simply the one you get without choosing.
const DefaultCredential = "default"

// ExportNone is the node.export value meaning: write nothing for this
// device, regardless of what the services it reaches offer.
const ExportNone = "none"

// Networks is a node's computed connection targets, keyed by network scope.
type Networks map[string]string

// NormalizeMAC writes a hardware address lower case with colons, so a value
// copied from a router's upper-case or dashed table is the same value.
func NormalizeMAC(mac string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(mac)), "-", ":")
}

// Network is one entry of networks.yaml: a name, and the range it covers
// when someone administers it.
type Network struct {
	Name    string `yaml:"name"`
	Subnet  string `yaml:"subnet"`
	Gateway string `yaml:"gateway"`
}

// Host contains device network facts, optionally bound to a deployment node.
// Alias, Zone and Attachment.Primary name it in DNS; see Naming.
type Host struct {
	// Alias is the host's DNS label. Empty publishes no name.
	Alias string `yaml:"alias,omitempty"`
	// Zone is one of Naming.Zones: the kind of machine the host is.
	Zone       string `yaml:"zone,omitempty"`
	Attachment `yaml:",inline"`
	Endpoints  map[string]Endpoint `yaml:"endpoints,omitempty"`
	Reaches    []string            `yaml:"reaches,omitempty"`
}

// Instance is one service running on a node, and one rendered configuration file.
type Instance struct {
	BackendFor    string `yaml:"backend_for,omitempty"`
	ActiveIngress string `yaml:"active_ingress,omitempty"`
	IngressSource string `yaml:"ingress_source,omitempty"`
	Program       `yaml:",inline"`
	Role          string `yaml:"role"`
	// Principal names the user whose credential this instance carries when
	// it dials its upstream. Empty means the instance carries its own. It
	// grants no access: validate requires the named user already to hold
	// every route the instance enters. Unwritten, derive.Model.Principal
	// derives it when users.yaml grants those routes to one user alone.
	Principal string `yaml:"principal"`
	// Process names the running program this instance belongs to, for
	// instances that share one: a server listening on two ports from one
	// configuration file is two instances, because each port has its own
	// principals and its own grants, and one process. Empty means this
	// instance is a process of its own.
	Process string `yaml:"process"`
}

// ValueUpstream names the values an instance reads from another instance.
type ValueUpstream struct {
	Instance string   `yaml:"instance"`
	Values   []string `yaml:"values"`
}

// Program is what an authored instance and a process both are: a
// service running on a node, with its ports, runtime, secrets and
// parameters.
type Program struct {
	Upstream *ValueUpstream `yaml:"upstream,omitempty"`
	// Name is the instance's id as written: unique within its node, which
	// already says where it runs.
	Name string `yaml:"id"`
	// ID is the instance's key across the inventory, <node>/<name>. Set by
	// Load, not part of the YAML; hops and dials name an instance by it.
	ID      string `yaml:"-"`
	Service string `yaml:"service"`
	Bind    string `yaml:"bind"`
	Ports   Ports  `yaml:"ports"`
	// Runtime says what delivers this process: platform.Host, platform.Docker
	// or platform.Podman. Unwritten, Load fills it from the node's own
	// `runtime`, and from platform.Host when the node writes none either.
	Runtime string `yaml:"runtime"`
	// Limits is what this program may use at most, key by key over its
	// service's own. See docs/inventory.md#what-a-program-may-use.
	Limits *limits.Limits `yaml:"limits"`
	// Containers is the container networks this instance joins, each one
	// of its node's `containers`, mapped to the fixed address it holds
	// there, or to "" when the runtime assigns one. Unwritten on a
	// containerised instance, Load fills the node's first; a host process
	// joins none. Two instances sharing a container network dial each other
	// by name, and an edge between them publishes nothing on the host. See
	// docs/inventory.md#container-networks.
	Containers map[string]string `yaml:"containers"`
	// ContainersDefaulted says Load filled Containers with the node's first
	// network because the instance wrote none: no file holds that entry.
	ContainersDefaulted bool `yaml:"-"`
	// NetworkOf says whose network this container uses: "" for its own, or
	// NetworkOfNode for its node's, where it listens and dials as a host process
	// does and joins no network. See
	// docs/inventory.md#a-container-on-its-nodes-network.
	NetworkOf string `yaml:"network_of"`
	// Networks is the network of networks.yaml this container is itself a
	// member of, beside its container networks, and what it holds there. Its
	// node's Uplinks says how it gets on. See
	// docs/inventory.md#a-container-on-a-network.
	Networks map[string]NetworkJoin `yaml:"networks"`
	// Self says which of its service's own secrets this instance holds,
	// and the keys of each one that is a set. Unwritten means every name
	// the service declares, which is the ordinary case; written, it is the
	// whole list, so `self: {}` means none of them. A key a port hands out
	// is a key this instance has whether or not it is written here, so the
	// keys are worth writing only for one no port hands out. See
	// docs/inventory.md#a-services-own-secrets.
	Self map[string][]string `yaml:"self"`
	// Values is this instance's own parameters — a Hysteria2 masquerade
	// target, a MicroBin public path, an nginx server block — whatever its
	// service and role need beyond where it runs and what it listens on.
	// rhumb does not read it; a template reads it by name. See
	// docs/inventory.md#an-instances-own-values.
	Values map[string]any `yaml:"values"`
	// Deploy is what starting this instance needs beyond the model: an
	// image, volumes, a restart policy. rhumb reads no key of it, exactly as
	// it reads no key of Values; the service's deploy.yaml does. It is
	// a second mapping rather than a corner of Values because the two have
	// different readers — Values configures the program, Deploy starts it.
	// Ports are not in it, and neither are secrets: the mapping is derived,
	// and the credential stays in the configuration file beside it. See
	// docs/inventory.md#what-a-container-needs-beyond-the-model.
	Deploy map[string]any `yaml:"deploy"`
	// Path is the file this instance was written in, relative to the
	// generator root: its node file, or its own file in the node's instance
	// directory. Set by Load, not part of the YAML.
	Path string `yaml:"-"`
	// Dials names services on its own node this instance calls in passing,
	// off any route: the caller's own name for the dependency to a hop,
	// <instance>:<port>. Load writes the node in. A call to another node is a
	// route that starts at the instance.
	// A dial is not an edge and grants nothing. See
	// docs/inventory.md#dialling-a-service-that-is-not-on-a-route.
	Dials map[string]string `yaml:"dials"`
}

// RuntimeOr is what delivers this process, platform.Host when the instance
// says nothing.
func (i Program) RuntimeOr() string {
	if i.Runtime == "" {
		return platform.Host
	}
	return i.Runtime
}

// NetworkJoin is what a container holds on a network it is a member of.
type NetworkJoin struct {
	IP  string `yaml:"ip"`
	MAC string `yaml:"mac"`
	// IPv6 says the container also uses IPv6 there. Its addresses and
	// routes are what the network's routers announce, so none is written.
	IPv6 bool `yaml:"ipv6"`
}

// ContainerNetwork is one entry of a node's `containers`: a network the
// node's container runtime holds, and the range it covers. The range is
// written rather than left to the runtime, because a runtime picks a
// different one on every machine that creates the network, and an address
// fixed inside it is only fixed if the range is.
type ContainerNetwork struct {
	Name    string `yaml:"name"`
	Subnet  string `yaml:"subnet"`
	Gateway string `yaml:"gateway"`
	// Router is the local ID of an instance with a fixed address on this network.
	Router string `yaml:"router,omitempty"`
}

// UnmarshalYAML checks the optional router using the strict network decoder.
func (c *ContainerNetwork) UnmarshalYAML(decode func(any) error) error {
	type fields ContainerNetwork
	if err := decode((*fields)(c)); err != nil {
		return err
	}
	if c.Router != "" {
		return nil
	}
	var keys map[string]yaml.Node
	if err := decode(&keys); err != nil {
		return err
	}
	if node, ok := keys[YAMLKey("ContainerNetwork.Router")]; ok {
		return fmt.Errorf("line %d: router must name a nonempty local instance id", node.Line)
	}
	return nil
}

// ContainerNames is the names of this node's container networks, in its
// preference order.
func (n Node) ContainerNames() []string {
	out := make([]string, len(n.Containers))
	for i, c := range n.Containers {
		out[i] = c.Name
	}
	return out
}

// JoinedContainers is the container networks inst joins, in its node's
// preference order. A network the node does not list is left out; the
// validator reports it.
func (n Node) JoinedContainers(inst Program) []ContainerNetwork {
	var out []ContainerNetwork
	for _, c := range n.Containers {
		if _, ok := inst.Containers[c.Name]; ok {
			out = append(out, c)
		}
	}
	return out
}

// SharedContainer is the first container network, in n's preference order,
// that both a and b join, or "" when they share none.
func (n Node) SharedContainer(a, b Program) string {
	for _, c := range n.Containers {
		_, inA := a.Containers[c.Name]
		_, inB := b.Containers[c.Name]
		if inA && inB {
			return c.Name
		}
	}
	return ""
}

// ContainerNames is the names of the container networks this instance
// joins, sorted.
func (i Program) ContainerNames() []string {
	if len(i.Containers) == 0 {
		return []string{}
	}
	return slices.Sorted(maps.Keys(i.Containers))
}

// Containerised reports whether this instance's process runs in a
// container, which is every runtime but platform.Host. It is what decides
// whether `bind` is a host's interfaces or a container's, and so what the
// graph badges and what a deploy.yaml describes.
func (i Program) Containerised() bool { return i.RuntimeOr() != platform.Host }

// NetworkOfNode is the one written value of Program.NetworkOf.
const NetworkOfNode = "node"

// OnNodeNetwork reports whether this program listens and dials on its node's own
// network: a host process, or a container that says so. Every other one has a
// network of its own. It is a question apart from what runs the program, which
// Containerised answers.
func (i Program) OnNodeNetwork() bool { return !i.Containerised() || i.NetworkOf == NetworkOfNode }

// HostGateway is the address at which p, a container on container networks of n,
// reaches the programs on n's own network: the gateway of the first of its
// networks, in n's order, that writes one.
func (n Node) HostGateway(p Program) (string, error) {
	if !platform.SharesKernel(n.Platform) {
		return "", fmt.Errorf("containers on %s run in a virtual machine, whose container networks do not lead to node %s", n.Platform, n.ID)
	}
	for _, c := range n.JoinedContainers(p) {
		if c.Gateway != "" {
			return c.Gateway, nil
		}
	}
	return "", fmt.Errorf("no container network it joins on node %s writes a gateway, the address of the node there", n.ID)
}

// IsUser reports whether a name is a user key, which is how a node group
// tells a person's devices from whoever hosts the machines.
func (r *Root) IsUser(name string) bool {
	_, ok := r.Users[name]
	return ok
}

// Protocol values a port may declare. TCP is the default, so a port that
// says nothing is a TCP port.
const (
	ProtocolTCP = "tcp"
	ProtocolUDP = "udp"
)

// Port is one listening port: its number, and the transport it listens on.
// Two ports collide only when they share an address, a number and a
// transport — a QUIC service on 443/udp and a web server on 443/tcp are
// both real and both correct.
type Port struct {
	Number   int    `yaml:"port"`
	Protocol string `yaml:"protocol"`
	// Self names the instance's own secrets everything granted on this port
	// also holds, in the order they are written — the order matters, since
	// the protocols taking more than one take them as a sequence. A `set`
	// secret is named <name>.<key>, anything else by name alone, and never
	// a field: a field is half a credential. See
	// docs/inventory.md#a-secret-several-people-hold.
	Self []string `yaml:"self"`
	// Published is the bare hostname this port answers to, for a port
	// reached from a browser. A reverse proxy in front matches its site
	// block on it, and the service behind renders the same string into its
	// own configuration — Vaultwarden's absolute URLs, cookie domain and
	// WebAuthn relying-party identifier are built from it, and a value that
	// disagrees with what the proxy serves breaks sign-in rather than the
	// page. It is a bare hostname and not a URL: the site block wants the
	// name alone, and a template needing a scheme writes one. See
	// docs/inventory.md#the-name-a-port-is-published-at.
	//
	// It is written as a string or a list; Published is the first name and
	// Names all of them, for a proxy answering to its own sites.
	Published string   `yaml:"-"`
	Names     []string `yaml:"-"`
	// Title and Description are what a page listing this port calls it and
	// says it is for — a portal card. Only a port a reverse proxy publishes
	// is listed.
	Title       string
	Description string
	// Proxy overrides, key by key, the proxy hints the service declares:
	// what a reverse proxy in front of this port must do for it.
	Proxy map[string]any
}

// portYAML is Port's mapping form as written.
type portYAML struct {
	Number      int            `yaml:"port"`
	Protocol    string         `yaml:"protocol"`
	Self        []string       `yaml:"self"`
	Published   yaml.Node      `yaml:"published"`
	Title       string         `yaml:"title"`
	Description string         `yaml:"description"`
	Proxy       map[string]any `yaml:"proxy"`
}

// SelfRef is one entry of Port.Self, split: the secret's name, and the key
// of it for a `set` secret.
type SelfRef struct {
	Name string
	Key  string
}

// ParseSelfRef splits "psk.users" into its name and key, and "tls_key" into
// a name alone.
func ParseSelfRef(ref string) SelfRef {
	if name, key, ok := strings.Cut(ref, "."); ok {
		return SelfRef{Name: name, Key: key}
	}
	return SelfRef{Name: ref}
}

// SelfNames is which of the service's own secrets this instance holds,
// given every name the service declares. An instance that says nothing
// holds them all; one that writes `self` holds what it names, plus whatever
// its ports hand out — naming a value on a port is saying the instance has
// it. The result keeps declared's order.
func (i Program) SelfNames(declared []string) []string {
	if i.Self == nil {
		return declared
	}
	held := map[string]bool{}
	for name := range i.Self {
		held[name] = true
	}
	for _, p := range i.Ports {
		for _, ref := range p.Self {
			held[ParseSelfRef(ref).Name] = true
		}
	}
	out := make([]string, 0, len(held))
	for _, name := range declared {
		if held[name] {
			out = append(out, name)
		}
	}
	return out
}

// SelfKeys is the keys of each `set` secret this instance holds: what its
// ports hand out, plus whatever it declares itself. The result is sorted,
// so a caller walking it produces the same order every time.
func (i Program) SelfKeys() map[string][]string {
	seen := map[string]map[string]bool{}
	note := func(name, key string) {
		if key == "" {
			return
		}
		if seen[name] == nil {
			seen[name] = map[string]bool{}
		}
		seen[name][key] = true
	}
	for _, p := range i.Ports {
		for _, ref := range p.Self {
			r := ParseSelfRef(ref)
			note(r.Name, r.Key)
		}
	}
	for name, keys := range i.Self {
		for _, key := range keys {
			note(name, key)
		}
	}
	out := make(map[string][]string, len(seen))
	for name, keys := range seen {
		list := slices.Sorted(maps.Keys(keys))
		out[name] = list
	}
	return out
}

// ProtocolOr is the port's transport, defaulting to TCP.
func (p Port) ProtocolOr() string {
	if p.Protocol == "" {
		return ProtocolTCP
	}
	return p.Protocol
}

// Ports is an instance's `ports` key: port name to port. A name is written
// against a bare number for the common case, and against a mapping when the
// transport has to be said:
//
//	ports:
//	  web: 8080
//	  main: {port: 443, protocol: udp}
type Ports map[string]Port

// UnmarshalYAML accepts both spellings above, so adding a protocol to one
// port does not rewrite the others.
func (ps *Ports) UnmarshalYAML(value *yaml.Node) error {
	var raw map[string]yaml.Node
	if err := value.Decode(&raw); err != nil {
		return err
	}
	out := make(Ports, len(raw))
	for name, node := range raw {
		var number int
		if err := node.Decode(&number); err == nil {
			out[name] = Port{Number: number}
			continue
		}
		var py portYAML
		if err := node.Decode(&py); err != nil {
			return fmt.Errorf("port %q: want a number or {port, protocol}: %w", name, err)
		}
		port := Port{Number: py.Number, Protocol: py.Protocol, Self: py.Self,
			Title: py.Title, Description: py.Description, Proxy: py.Proxy}
		switch py.Published.Kind {
		case 0:
		case yaml.ScalarNode:
			port.Names = []string{py.Published.Value}
		default:
			if err := py.Published.Decode(&port.Names); err != nil {
				return fmt.Errorf("port %q: published: want a name or a list of names: %w", name, err)
			}
		}
		if len(port.Names) > 0 {
			port.Published = port.Names[0]
		}
		switch port.ProtocolOr() {
		case ProtocolTCP, ProtocolUDP:
		default:
			return fmt.Errorf("port %q: protocol %q is not %s or %s", name, port.Protocol, ProtocolTCP, ProtocolUDP)
		}
		out[name] = port
	}
	*ps = out
	return nil
}

// PortsOf builds Ports from plain numbers, for a caller writing them in Go
// rather than parsing YAML — a test, or a fixture.
func PortsOf(numbers map[string]int) Ports {
	out := make(Ports, len(numbers))
	for name, n := range numbers {
		out[name] = Port{Number: n}
	}
	return out
}

// Numbers is the port numbers by name, for a caller that needs no transport
// — a template's `ports` datasource, a report of what an instance listens on.
func (ps Ports) Numbers() map[string]int {
	out := make(map[string]int, len(ps))
	for name, p := range ps {
		out[name] = p.Number
	}
	return out
}

// Node is one nodes/*.yaml file: a machine or a device.
// Artifact binds a node to a file manifest. Keep YAML order for each.
type Artifact struct {
	Exports map[string]ArtifactExport `yaml:"exports,omitempty"`
	Values  yaml.Node                 `yaml:"values,omitempty"`
}

// ArtifactExport selects one already granted file by user and export name.
type ArtifactExport struct {
	User   string `yaml:"user"`
	Export string `yaml:"export"`
}

type Node struct {
	Artifacts map[string]Artifact `yaml:"artifacts,omitempty"`
	ID        string              `yaml:"id"`
	Host      string              `yaml:"host,omitempty"`
	Owner     string              `yaml:"owner"`
	// Group is the directory this node's file sits in under nodes/, and is
	// not written in the file: nodes/dana/phone.yaml is grouped under
	// "dana", nodes/cloud/sea1.yaml under "cloud". A file
	// directly in nodes/ has none. A group only sorts files: rhumb reads
	// nothing more into it, and never an owner — Owner is always written.
	Group string `yaml:"-"`
	// Networks says where others can reach this node: network name to
	// address. It is computed from Host, never authored here.
	Networks Networks `yaml:"-"`
	// Reaches is computed from Host and lists outbound networks without
	// being reachable on them — a phone or a laptop on the home LAN. Every
	// node reaches every network it has an endpoint on, and every node
	// reaches Root.Universal implicitly. Host.Reaches supplies the remaining
	// explicit scopes. See
	// docs/inventory.md#reached-and-reaching.
	Reaches []string `yaml:"-"`
	// Containers is the container networks on this machine, in preference
	// order: the first is the one a containerised instance joins when it
	// names none, and two instances sharing several dial over the first of
	// them. Each is a scope inside the node's loopback. See
	// docs/inventory.md#container-networks.
	Containers []ContainerNetwork `yaml:"containers"`
	// Uplinks is, per network of networks.yaml, the device on this machine
	// its containers get on that network through. See
	// docs/inventory.md#a-container-on-a-network.
	Uplinks map[string]string `yaml:"uplinks"`
	// Runtime is what delivers an instance on this node that writes no
	// `runtime` of its own. Empty means platform.Host.
	Runtime string `yaml:"runtime"`
	// Logging is the default for generated Compose services on this node.
	Logging *logging.Logging `yaml:"logging,omitempty"`
	// Platform is the machine's GOOS/GOARCH, such as "linux/amd64": which
	// release of a program a bundle for this node carries. Empty leaves it
	// to whoever builds the bundle. It is carried into the manifest and read
	// nowhere else.
	Platform string `yaml:"platform"`
	// ServiceManager is what runs the machine's services, and what a bundle
	// of a host process registers with. Empty means the platform's default.
	// Carried into the manifest. See docs/inventory.md#what-runs-the-process.
	ServiceManager string `yaml:"service_manager"`
	// Download is when a bundle for this node downloads a release when
	// its builder does not say: "build", into the bundle, for a machine
	// that cannot reach the release, or "install", on the machine. Empty
	// leaves it to the builder's default. Carried into the manifest.
	Download string `yaml:"download"`
	// Dirs is where bundles for this node are installed. Carried into the
	// manifest. See docs/inventory.md#where-programs-are-installed.
	Dirs Dirs `yaml:"dirs"`
	// Accounts is this machine's POSIX accounts by name, for templates that
	// must write numeric owners: a file on a volume keeps the number, so the
	// number is written once, here. See
	// docs/inventory.md#a-nodes-accounts.
	Accounts map[string]Account `yaml:"accounts"`
	// Export narrows what is written for this device to one of the ways the
	// services it reaches offer, or ExportNone to write nothing at all.
	// Empty takes every way they offer. See
	// docs/inventory.md#which-export-a-person-receives.
	Export string `yaml:"export"`
	// Profiles are the uses this device is put to, by name — "singbox",
	// "browser" — each written out as its own set of files. A device with
	// none is written out once, as Export says; a device with profiles is
	// written out once per profile, and each profile's Export takes the
	// device's place. The two are not written together. See
	// docs/inventory.md#a-device-with-several-profiles.
	Profiles map[string]Profile `yaml:"profiles"`
	// Instances are the authored services, including process members.
	Instances []Instance `yaml:"-"`
	// Overrides pin an instance derived for this node.
	Overrides []Override `yaml:"-"`
	// ProcessDecls is the authored programs. Their runtime and members are
	// resolved by resolve.Graph.Processes.
	ProcessDecls map[string]ProcessDecl `yaml:"processes"`
	// Credential names which of its owner's credentials this device uses.
	// Empty means DefaultCredential. Two devices naming the same one hold
	// the same secret — one password across a laptop and a phone is a thing
	// people do, and the model says it rather than inventing two values the
	// server would then have to carry.
	Credential string `yaml:"credential"`

	// Path is the file's path, relative to the generator root. Set by Load,
	// not part of the YAML.
	Path string `yaml:"-"`
	// Broken is the parse error if the file is not valid YAML or not a
	// mapping, and empty otherwise. Fields above are valid only when this is
	// empty.
	Broken string `yaml:"-"`
}

// Profile is one use a device is put to. All of a device's profiles carry
// the device's one credential: they are several files, not several accounts.
type Profile struct {
	// Export narrows this profile's files to one of the ways the services it
	// reaches offer, exactly as a device's own `export` does. Empty takes
	// every way they offer.
	Export string `yaml:"export"`
	// Values are handed to the template as the instance's own values, as an
	// authored override's are. An override pinning one of this profile's
	// files wins over them key by key.
	Values map[string]any `yaml:"values"`
	// Access narrows this profile to some of the routes the device's
	// credential opens. Empty takes every one of them.
	Access        []string `yaml:"access"`
	AccessWritten []string `yaml:"-"`
	// Runs names the service whose program runs this profile's file on the
	// device. Set, the export also writes a manifest, so a deployment tool
	// can install the file as that program's configuration. Empty, the file
	// is for a person, who pastes it wherever it goes.
	Runs string `yaml:"runs"`
	// Bind and Ports are where a profile that runs a program listens, as an
	// instance's are: the profile is one process of the runs service, and
	// that service's template renders it. A profile for a person has
	// neither; its listener is in its export's values.
	Bind  string `yaml:"bind"`
	Ports Ports  `yaml:"ports"`
	// Limits is what the program of Runs may use at most, as an instance's is.
	Limits *limits.Limits `yaml:"limits"`
	// Deploy is how the program of Runs is kept running on this device, over
	// what its service writes. It takes the keys of runmode and no other.
	Deploy map[string]any `yaml:"deploy"`
}

// ProfileNames is n's profile names, sorted.
func (n Node) ProfileNames() []string {
	if len(n.Profiles) == 0 {
		return []string{}
	}
	return slices.Sorted(maps.Keys(n.Profiles))
}

// CredentialOr is the credential this device uses, defaulting to
// DefaultCredential.
func (n Node) CredentialOr() string {
	if n.Credential != "" {
		return n.Credential
	}
	return DefaultCredential
}

// User is one entry of users.yaml: a logical identity, not a Linux account.
type User struct {
	// Username is the account name the services see. Empty means it is the
	// same as the user's own map key — see UsernameOr.
	Username string `yaml:"username"`
	// Devices is DevicesNone for a person this inventory has no node file
	// for, and empty otherwise. An assertion, not a switch. See DevicesNone.
	Devices string `yaml:"devices"`
	// Export is the `export` for the files this person carries themselves:
	// the credentials no device of theirs names have no node to carry an
	// `export`, so it is written here instead and means the same thing.
	// Empty takes every way the services they reach offer.
	Export string `yaml:"export"`
	// Credentials are this person's credentials, by name. A person who
	// declares none has one called DefaultCredential.
	//
	// How many credentials someone keeps is theirs to decide, not the
	// service's: one password across every device is as legitimate as one
	// per device, and the server carries whatever number results. A device
	// names which one it uses; two naming the same one share a value.
	Credentials map[string]Credential `yaml:"credentials"`
	// Access is the routes granted, with every @set expanded by Load.
	// AccessWritten is the list as written, for a tool rewriting the file.
	Access        []string `yaml:"access"`
	AccessWritten []string `yaml:"-"`
}

// Credential is one of a person's credentials: what it is for, and which of
// their routes it opens.
type Credential struct {
	// Note says where this credential is used — free text rhumb never reads.
	Note string `yaml:"note"`
	// Reaches names additional networks where the person can use a credential
	// without a modeled device. The universal network remains implicit.
	Reaches []string `yaml:"reaches"`
	// Access narrows this credential to some of the person's routes. Empty
	// takes every route they are granted, which is what a credential means
	// without one. It may name only routes the person holds: access is
	// granted to the person, and a credential chooses among what they
	// already have rather than reaching past it. See
	// docs/inventory.md#a-credential-may-open-fewer-routes.
	Access        []string `yaml:"access"`
	AccessWritten []string `yaml:"-"`
}

// CredentialNames returns this person's credential names in a stable order,
// or DefaultCredential alone when they declare none.
func (u User) CredentialNames() []string {
	if len(u.Credentials) == 0 {
		return []string{DefaultCredential}
	}
	out := slices.Sorted(maps.Keys(u.Credentials))
	return out
}

// AccessFor returns the routes one of this person's credentials opens: the
// credential's own list when it narrows, and the person's whole access
// otherwise. A name this person does not keep gets nothing, so a caller need
// not check first — validation reports the name, and a grant on nothing is
// the safe reading of it in the meantime.
func (u User) AccessFor(credential string) []string {
	c, ok := u.Credentials[credential]
	switch {
	case !ok && len(u.Credentials) == 0 && credential == DefaultCredential:
		// The credential a person has when they declare none.
	case !ok:
		return nil
	case len(c.Access) > 0:
		return c.Access
	}
	return u.Access
}

// OpensRoute reports whether one of this person's credentials opens a route.
func (u User) OpensRoute(credential, route string) bool {
	return slices.Contains(u.AccessFor(credential), route)
}

// Account is the name a service's own table calls one of this person's
// credentials: the username and the credential, always both, so that the
// table reads the same whether someone keeps one credential or five and
// adding a second never renames the first.
func (u User) Account(key, credential string) string {
	return u.UsernameOr(key) + "-" + credential
}

// UsernameOr returns u.Username, or key — the user's own map key — when
// Username is empty.
func (u User) UsernameOr(key string) string {
	if u.Username != "" {
		return u.Username
	}
	return key
}

// Route is one entry of routes.yaml: an ordered list of hops.
type Route struct {
	Hops []string `yaml:"hops"`
	Also []string `yaml:"also,omitempty"`
	Name string   `yaml:"name,omitempty"`
	// Scope is the group the route is written under in routes.yaml: a
	// network name or a node id, the place a client must be to use it.
	// Empty is a route written at the top level, reachable wherever its
	// entry is. The route's key is <scope>/<name> when Scope is set. Set by
	// Load, not part of the YAML. See docs/inventory.md#route-scopes.
	Scope string `yaml:"-"`
}

// Link is one entry of links.yaml: a session one instance opens to another
// instance's port on another node, which route traffic may travel inside.
// From is an instance ID, with no port, since it listens on nothing for
// this; To is a hop, <node>/<instance>:<port>. See docs/links.md.
type Link struct {
	From string `yaml:"from"`
	To   string `yaml:"to"`
}

// RouteScope splits a route key into its scope and its name within the
// scope. A top-level route has no scope.
func RouteScope(key string) (scope, name string) {
	if i := strings.LastIndex(key, QualifiedSep); i >= 0 {
		return key[:i], key[i+1:]
	}
	return "", key
}

// Root is a generator root's parsed inventory.
type Root struct {
	// Nodes is every nodes/*.yaml file, sorted by file name, whether or not
	// it parses cleanly.
	Nodes []Node

	// Users is users.yaml's users map, keyed by user identifier.
	Users map[string]User
	// Sets is users.yaml's `sets`: named lists of routes an access list
	// names as @<set>. Load expands them; see
	// docs/inventory.md#named-sets.
	Sets map[string][]string

	// Routes is routes.yaml's `routes` map, keyed by route name.
	Routes map[string]Route

	// Links is links.yaml's `links` map, keyed by link name. Nil when the
	// file does not exist, which is an inventory with no links.
	Links map[string]Link

	// Networks is networks.yaml's preference-ordered list.
	Networks []string
	// Universal is networks.yaml's `universal` key: the one network every
	// node can reach without saying so. Empty means nothing is implicit.
	Universal string
	// NetworkInfo is each network's subnet and gateway, by name.
	NetworkInfo map[string]Network

	// Hosts is hosts.yaml's `hosts` map, keyed by host identifier.
	Hosts map[string]Host

	// Devices is hosts.yaml's `devices` map, keyed by alias: appliances
	// nothing is deployed to.
	Devices map[string]Device

	// Naming is naming.yaml: how names are built and identifiers match.
	Naming Naming

	// Names is names.yaml's optional alias-to-target map.
	Names map[string]string

	// Problems holds file and host resolution diagnostics in report order.
	Problems []diag.Problem
}

// Load parses a generator root's inventory. A missing nodes/ directory or a
// missing top-level file is an empty result for that part, not an error —
// whether the inventory is complete is validate's job, not this one's. The
// root itself not existing is an error.
func Load(root string) (*Root, error) {
	if _, err := os.Stat(root); err != nil {
		return nil, fmt.Errorf("inventory: reading root: %w", err)
	}

	rt := &Root{}

	nodes, err := loadNodes(root)
	if err != nil {
		return nil, err
	}
	rt.Nodes = nodes

	users, sets, brokenUsers, err := loadUsers(root)
	if err != nil {
		return nil, err
	}
	rt.Users, rt.Sets = users, sets
	expandSets(rt)

	routes, brokenRoutes, err := loadRoutes(root)
	if err != nil {
		return nil, err
	}
	rt.Routes = routes

	links, brokenLinks, err := loadLinks(root)
	if err != nil {
		return nil, err
	}
	rt.Links = links

	networks, universal, brokenNetworks, err := loadNetworks(root)
	if err != nil {
		return nil, err
	}
	rt.Universal = universal
	rt.NetworkInfo = map[string]Network{}
	for _, n := range networks {
		rt.Networks = append(rt.Networks, n.Name)
		rt.NetworkInfo[n.Name] = n
	}

	hosts, brokenHosts, err := loadHosts(root)
	if err != nil {
		return nil, err
	}
	rt.Hosts, rt.Devices = hosts.Hosts, hosts.Devices
	names, brokenNames, err := loadNames(root)
	if err != nil {
		return nil, err
	}
	rt.Names = names
	naming, brokenNaming, err := loadNaming(root)
	if err != nil {
		return nil, err
	}
	rt.Naming = naming
	rt.addFileProblem(NamingFilename, brokenNaming)

	// Hosts before names: names resolve against hosts.
	rt.addFileProblem(HostsFilename, brokenHosts)
	rt.addFileProblem(NamesFilename, brokenNames)
	for _, node := range rt.Nodes {
		rt.addFileProblem(node.Path, node.Broken)
	}
	rt.addFileProblem(UsersFilename, brokenUsers)
	rt.addFileProblem(RoutesFilename, brokenRoutes)
	rt.addFileProblem(LinksFilename, brokenLinks)
	rt.addFileProblem(NetworksFilename, brokenNetworks)
	rt.normalize()

	return rt, nil
}

// relTo is path relative to root, or path itself when it has none.
func relTo(root, path string) string {
	if rel, err := filepath.Rel(root, path); err == nil {
		return rel
	}
	return path
}

func loadNodes(root string) ([]Node, error) {
	dir := filepath.Join(root, NodesDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("inventory: reading %s: %w", dir, err)
	}

	var nodes []Node
	rootInstanceDirs := map[string]bool{}
	read := func(path, group string) {
		relPath := relTo(root, path)

		node := Node{Path: relPath, Group: group}
		data, err := os.ReadFile(path)
		if err != nil {
			node.Broken = diag.ReadFailure(err)
			nodes = append(nodes, node)
			return
		}
		instanceDir, err := decodeNode(data, &node)
		node.Path = relPath
		for i := range node.Instances {
			node.Instances[i].Path = relPath
		}
		if group == "" && instanceDir != "" {
			rootInstanceDirs[instanceDir] = true
		}
		if err == nil && instanceDir != "" {
			var instances []Instance
			instances, err = loadInstanceDir(root, filepath.Join(filepath.Dir(path), instanceDir))
			if err == nil {
				node.Instances = instances
			}
		}
		if err != nil {
			// decodeStrict may have partially populated node before failing;
			// start clean so a broken node carries no half-parsed fields.
			node = Node{Path: relPath, Group: group, Broken: err.Error()}
		}
		node.Group = group
		splitOverrides(&node)
		qualifyInstances(&node)
		nodes = append(nodes, node)
	}
	for _, entry := range entries {
		if !entry.IsDir() && filepath.Ext(entry.Name()) == ".yaml" {
			read(filepath.Join(dir, entry.Name()), "")
		}
	}
	for _, entry := range entries {
		if !entry.IsDir() || rootInstanceDirs[entry.Name()] {
			continue
		}
		// One level of grouping: nodes/<group>/<node>.yaml. A second
		// level is not read, so a directory is a group and never a path.
		group := entry.Name()
		inner, err := os.ReadDir(filepath.Join(dir, group))
		if err != nil {
			return nil, fmt.Errorf("inventory: reading %s: %w", filepath.Join(dir, group), err)
		}
		for _, sub := range inner {
			if sub.IsDir() || filepath.Ext(sub.Name()) != ".yaml" {
				continue
			}
			read(filepath.Join(dir, group, sub.Name()), group)
		}
	}

	slices.SortFunc(nodes, func(a, b Node) int { return cmp.Compare(a.Path, b.Path) })
	return nodes, nil
}

// instancesRef is the mapping form of a node's `instances` key: the name of
// a directory beside the node file holding instances in YAML files.
type instancesRef struct {
	Directory string `yaml:"directory"`
}

// MovedProgramPath is where an instance or override file at path sits once
// its node file moves from oldNode to newNode. A program written in the node
// file moves with it; one in the node's instance directory, which is always
// one directory beside the node file, moves with that directory.
func MovedProgramPath(path, oldNode, newNode string) string {
	if path == oldNode {
		return newNode
	}
	if path == "" || filepath.Dir(oldNode) == filepath.Dir(newNode) {
		return path
	}
	return filepath.Join(filepath.Dir(newNode), filepath.Base(filepath.Dir(path)), filepath.Base(path))
}

// nodeFile and nodeFileWithDirectory are a node file in each form of its
// `instances` key. They are named because a strict decode error names the type.
type nodeFile struct {
	Node      `yaml:",inline"`
	Instances []Instance `yaml:"instances"`
}

type nodeFileWithDirectory struct {
	Node      `yaml:",inline"`
	Instances instancesRef `yaml:"instances"`
}

// decodeNode decodes a node file whose `instances` key is either the inline
// list or an instancesRef, and returns the directory the latter names. Both
// forms are decoded strictly from the original bytes, so an error's line
// number is the file's own. The directory is returned even when decoding
// fails, so a broken node's instance directory is not mistaken for a group.
func decodeNode(data []byte, node *Node) (string, error) {
	var peek struct {
		Instances yaml.Node `yaml:"instances"`
		Host      yaml.Node `yaml:"host"`
		Logging   yaml.Node `yaml:"logging"`
	}
	if err := yaml.Unmarshal(data, &peek); err != nil {
		return "", err
	}
	if peek.Host.Kind != 0 && (peek.Host.Kind != yaml.ScalarNode || peek.Host.Tag == "!!null" || peek.Host.Value == "") {
		return "", errors.New("host must name a nonempty host identifier")
	}
	dirName := ""
	if peek.Instances.Kind != yaml.MappingNode {
		var doc nodeFile
		if err := decodeStrict(data, &doc); err != nil {
			return "", err
		}
		*node = doc.Node
		node.Instances = doc.Instances
	} else {
		var ref instancesRef
		_ = peek.Instances.Decode(&ref)
		dirName = ref.Directory
		if dirName == "" || dirName == "." || dirName == ".." || filepath.Base(dirName) != dirName {
			return "", errors.New("instances.directory must name a directory beside the node file")
		}
		var doc nodeFileWithDirectory
		if err := decodeStrict(data, &doc); err != nil {
			return dirName, err
		}
		*node = doc.Node
	}
	// YAML skips pointer unmarshalling for null, including an alias to null.
	if peek.Logging.Kind != 0 && node.Logging == nil {
		_, err := logging.Parse(&peek.Logging)
		return dirName, err
	}
	return dirName, nil
}

func loadInstanceDir(root, dir string) ([]Instance, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("reading instance directory %s: %s", relTo(root, dir), diag.ReadFailure(err))
	}
	var instances []Instance
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".yaml" {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		relPath := relTo(root, path)
		if entry.IsDir() {
			return nil, fmt.Errorf("instance file %s is a directory", relPath)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("reading instance file %s: %s", relPath, diag.ReadFailure(err))
		}
		var doc yaml.Node
		if err := yaml.Unmarshal(data, &doc); err != nil {
			return nil, fmt.Errorf("instance file %s: %w", relPath, err)
		}
		if len(doc.Content) == 0 {
			return nil, fmt.Errorf("instance file %s: empty document", relPath)
		}
		switch doc.Content[0].Kind {
		case yaml.MappingNode:
			var instance Instance
			if err := decodeStrict(data, &instance); err != nil {
				return nil, fmt.Errorf("instance file %s: %w", relPath, err)
			}
			instance.Path = relPath
			instances = append(instances, instance)
		case yaml.SequenceNode:
			var group []Instance
			if err := decodeStrictKind(data, &group, yaml.SequenceNode); err != nil {
				return nil, fmt.Errorf("instance file %s: %w", relPath, err)
			}
			for i := range group {
				group[i].Path = relPath
			}
			instances = append(instances, group...)
		default:
			return nil, fmt.Errorf("instance file %s: expected an instance mapping or list", relPath)
		}
	}
	return instances, nil
}

func loadUsers(root string) (map[string]User, map[string][]string, string, error) {
	path := filepath.Join(root, UsersFilename)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, "", nil
		}
		return nil, nil, "", fmt.Errorf("inventory: reading %s: %w", path, err)
	}

	var doc usersFile
	if err := decodeStrict(data, &doc); err != nil {
		return nil, nil, err.Error(), nil
	}
	return doc.Users, doc.Sets, "", nil
}

func loadRoutes(root string) (map[string]Route, string, error) {
	path := filepath.Join(root, RoutesFilename)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, "", nil
		}
		return nil, "", fmt.Errorf("inventory: reading %s: %w", path, err)
	}

	var doc routesFile
	if err := decodeStrict(data, &doc); err != nil {
		return nil, err.Error(), nil
	}
	// A key is a route when its value holds `hops`, and a scope otherwise:
	// a mapping of route names to routes, each keyed <scope>/<name>.
	routes := map[string]Route{}
	decode := func(node *yaml.Node, v any) error {
		raw, err := yaml.Marshal(node)
		if err != nil {
			return err
		}
		return decodeStrict(raw, v)
	}
	for key, node := range doc.Routes {
		if node.Kind != yaml.MappingNode {
			return nil, fmt.Sprintf("%s: routes.%s: want a route or a scope of routes", path, key), nil
		}
		if hops, _ := mappingValue(&node, "hops"); hops != nil {
			var r Route
			if err := decode(&node, &r); err != nil {
				return nil, fmt.Sprintf("%s: routes.%s: %s", path, key, err), nil
			}
			routes[key] = r
			continue
		}
		var group map[string]Route
		if err := decode(&node, &group); err != nil {
			return nil, fmt.Sprintf("%s: routes.%s: %s", path, key, err), nil
		}
		for name, r := range group {
			r.Scope = key
			routes[QualifiedID(key, name)] = r
		}
	}
	return routes, "", nil
}

func loadLinks(root string) (map[string]Link, string, error) {
	path := filepath.Join(root, LinksFilename)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, "", nil
		}
		return nil, "", fmt.Errorf("inventory: reading %s: %w", path, err)
	}
	var doc linksFile
	if err := decodeStrict(data, &doc); err != nil {
		return nil, err.Error(), nil
	}
	return doc.Links, "", nil
}

func loadHosts(root string) (hostsFile, string, error) {
	path := filepath.Join(root, HostsFilename)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return hostsFile{}, "", nil
		}
		return hostsFile{}, "", fmt.Errorf("inventory: reading %s: %w", path, err)
	}
	if err := checkHostMappings(data); err != nil {
		return hostsFile{}, err.Error(), nil
	}
	var doc hostsFile
	if err := decodeStrict(data, &doc); err != nil {
		return hostsFile{}, err.Error(), nil
	}
	for _, h := range doc.Hosts {
		normalizeMACs(h.Interfaces)
	}
	for _, d := range doc.Devices {
		normalizeMACs(d.Interfaces)
	}
	return doc, "", nil
}

func normalizeMACs(interfaces map[string]Interface) {
	for key, iface := range interfaces {
		iface.MAC = NormalizeMAC(iface.MAC)
		interfaces[key] = iface
	}
}

func loadNetworks(root string) (networks []Network, universal string, broken string, err error) {
	path := filepath.Join(root, NetworksFilename)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, "", "", nil
		}
		return nil, "", "", fmt.Errorf("inventory: reading %s: %w", path, err)
	}

	var doc networksFile
	if err := decodeStrict(data, &doc); err != nil {
		return nil, "", err.Error(), nil
	}
	return doc.Networks, doc.Universal, "", nil
}

// decodeStrict decodes data into v, rejecting unknown fields and a document
// that is not a mapping.
func decodeStrict(data []byte, v any) error {
	return decodeStrictKind(data, v, yaml.MappingNode)
}

func decodeStrictKind(data []byte, v any, kind yaml.Kind) error {
	shape := yaml.NewDecoder(strings.NewReader(string(data)))
	var doc yaml.Node
	if err := shape.Decode(&doc); err != nil {
		return err
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != kind {
		if kind == yaml.SequenceNode {
			return errors.New("document must be a sequence")
		}
		return errors.New("document must be a mapping")
	}
	var trailing yaml.Node
	if err := shape.Decode(&trailing); err != io.EOF {
		if err != nil {
			return err
		}
		return errors.New("expected exactly one YAML document")
	}
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	dec.KnownFields(true)
	return dec.Decode(v)
}

// QualifiedSep separates a node from an instance name in an instance's ID.
const QualifiedSep = "/"

// QualifiedID is local's ID within scope: an instance, override or process
// on a node, or a route in its scope. It is the one way such an ID is made.
func QualifiedID(scope, local string) string { return scope + QualifiedSep + local }

// Override pins the bind, ports and values of an instance derived for
// a client node. It is written under `instances:` without a `service`.
type Override struct {
	Name   string         `yaml:"id"`
	ID     string         `yaml:"-"`
	Path   string         `yaml:"-"`
	Bind   string         `yaml:"bind"`
	Ports  Ports          `yaml:"ports"`
	Values map[string]any `yaml:"values"`
	// Unpinned is the keys the entry writes beyond what an override may
	// pin, sorted, for validate to report. Nothing reads their values.
	Unpinned []string `yaml:"-"`
}

// Pinned is the override as a program: what a reader of ports, bind and
// values sees for the derived instance it pins.
func (o Override) Pinned() Program {
	return Program{Name: o.Name, ID: o.ID, Path: o.Path, Bind: o.Bind, Ports: o.Ports, Values: o.Values}
}

// HasService reports whether the declaration names a service.
func (d ProcessDecl) HasService() bool { return d.Service != "" }

// ProcessDecl is the authored configuration for a program shared by members.
type ProcessDecl struct {
	Upstream *ValueUpstream      `yaml:"upstream,omitempty"`
	Service  string              `yaml:"service"`
	Values   map[string]any      `yaml:"values"`
	Deploy   map[string]any      `yaml:"deploy"`
	Limits   *limits.Limits      `yaml:"limits"`
	Self     map[string][]string `yaml:"self"`
}

// ProcessName reports the declared membership, when present.
func (i Instance) ProcessName() (string, bool) { return i.Process, i.Process != "" }

// HasProcess reports whether name names a declared process on this node.
func (n Node) HasProcess(name string) bool {
	_, declared := n.ProcessDecls[name]
	return name != "" && declared
}

// RunsAs is the ID of what runs inst on n: the declared process it belongs
// to, or the instance itself. Members of one process share a container.
func (n Node) RunsAs(inst Instance) string {
	if n.HasProcess(inst.Process) {
		return QualifiedID(n.ID, inst.Process)
	}
	return inst.ID
}

func splitOverrides(node *Node) {
	authored := node.Instances[:0]
	for _, inst := range node.Instances {
		if inst.Service != "" {
			authored = append(authored, inst)
			continue
		}
		o := Override{
			Name: inst.Name, Path: inst.Path,
			Bind: inst.Bind, Ports: inst.Ports, Values: inst.Values, Unpinned: unpinned(inst),
		}
		if node.Broken == "" {
			o.ID = QualifiedID(node.ID, inst.Name)
		}
		node.Overrides = append(node.Overrides, o)
	}
	clear(node.Instances[len(authored):])
	node.Instances = authored
}

// unpinned is the keys an override entry writes that only an authored
// instance may set.
func unpinned(inst Instance) []string {
	var keys []string
	for field, set := range map[Field]bool{
		"Instance.IngressSource": inst.IngressSource != "",
		"Instance.ActiveIngress": inst.ActiveIngress != "",
		"Instance.BackendFor":    inst.BackendFor != "",
		"Instance.Role":          inst.Role != "", "Instance.Principal": inst.Principal != "",
		"Program.Upstream": inst.Upstream != nil,
		"Instance.Process": inst.Process != "", "Program.Dials": len(inst.Dials) > 0,
		"Program.Runtime": inst.Runtime != "", "Program.Containers": len(inst.Containers) > 0,
		"Program.Networks": len(inst.Networks) > 0, "Program.NetworkOf": inst.NetworkOf != "",
		"Program.Self": inst.Self != nil, "Program.Deploy": len(inst.Deploy) > 0,
		"Program.Limits": inst.Limits != nil,
	} {
		if set {
			keys = append(keys, YAMLKey(field))
		}
	}
	slices.Sort(keys)
	return keys
}

// normalize computes, from what the files say, the forms Load adds to them:
// each node's networks and reaches from hosts.yaml with their problems. It
// replaces what it computed before, so the result depends only on the
// authored fields.
func (r *Root) normalize() { r.resolveHosts() }

// Normalized is a deep copy of r with the forms Load computes computed
// again. A caller that edited the authored fields of its own copy asks for
// this rather than writing computed fields itself.
func (r *Root) Normalized() *Root {
	c := r.Clone()
	c.normalize()
	return c
}

// LocalName is the part of an instance ID after its node: what the instance
// file wrote, and what names its container, its export directory and its
// hostname on a container network. A derived instance's ID has no node part
// and is returned whole.
func LocalName(id string) string {
	if i := strings.LastIndex(id, QualifiedSep); i >= 0 {
		return id[i+1:]
	}
	return id
}

// FlatID is an instance ID with its separator replaced, for a place that
// needs the whole ID as one path segment or account name.
func FlatID(id string) string {
	return strings.ReplaceAll(id, QualifiedSep, "-")
}

// ContainerBind is the only bind a container with a network of its own has: inside
// it every interface is the container's own, and what reaches it from
// the host is the mapping, not the bind.
const ContainerBind = "0.0.0.0"

// qualifyInstances sets each instance's ID to <node>/<name>, fills what an
// instance takes from its node — runtime, container network, bind — and
// writes the node into every dial that leaves it out.
func qualifyInstances(node *Node) {
	if node.Broken != "" {
		return
	}
	for i := range node.Instances {
		inst := &node.Instances[i]
		inst.ID = QualifiedID(node.ID, inst.Name)
		// What runs the process, which container network it joins and
		// what it binds follow from the node unless the instance says
		// otherwise. Inside a container the only bind that is reachable at
		// all is every interface: who gets in is the host mapping's to say.
		if inst.Runtime == "" {
			inst.Runtime = node.Runtime
		}
		if !inst.OnNodeNetwork() {
			if len(inst.Containers) == 0 && len(node.Containers) > 0 {
				inst.Containers = map[string]string{node.Containers[0].Name: ""}
				inst.ContainersDefaulted = true
			}
			if inst.Bind == "" {
				inst.Bind = ContainerBind
			}
		}
		for network, join := range inst.Networks {
			join.MAC = NormalizeMAC(join.MAC)
			inst.Networks[network] = join
		}
		if len(inst.Dials) == 0 {
			continue
		}
		dials := make(map[string]string, len(inst.Dials))
		for name, raw := range inst.Dials {
			if !strings.Contains(raw, QualifiedSep) {
				raw = QualifiedID(node.ID, raw)
			}
			dials[name] = raw
		}
		inst.Dials = dials
	}
}

// mappingValue is the value under key in a mapping node, or nil.
func mappingValue(node *yaml.Node, key string) (*yaml.Node, bool) {
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1], true
		}
	}
	return nil, false
}

// SetPrefix marks an access entry naming a set rather than a route.
const SetPrefix = "@"

// ExpandAccess is list with every @set replaced by its routes, in order,
// each route once. An unknown set is kept as written, for validate to name.
func ExpandAccess(list []string, sets map[string][]string) []string {
	if list == nil {
		return nil
	}
	out := make([]string, 0, len(list))
	seen := map[string]bool{}
	add := func(s string) {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, entry := range list {
		name, isSet := strings.CutPrefix(entry, SetPrefix)
		members, ok := sets[name]
		if !isSet || !ok {
			add(entry)
			continue
		}
		for _, route := range members {
			add(route)
		}
	}
	return out
}

// expandSets fills every access list from its written form.
func expandSets(rt *Root) {
	for key, u := range rt.Users {
		u.AccessWritten = u.Access
		u.Access = ExpandAccess(u.Access, rt.Sets)
		for name, c := range u.Credentials {
			c.AccessWritten = c.Access
			c.Access = ExpandAccess(c.Access, rt.Sets)
			u.Credentials[name] = c
		}
		rt.Users[key] = u
	}
	for i := range rt.Nodes {
		for name, p := range rt.Nodes[i].Profiles {
			p.AccessWritten = p.Access
			p.Access = ExpandAccess(p.Access, rt.Sets)
			rt.Nodes[i].Profiles[name] = p
		}
	}
}

// Account is one POSIX account on a node: its uid, and its primary group's
// gid and name. An unwritten group is the account's own name, and an
// unwritten gid its uid.
type Account struct {
	UID   int    `yaml:"uid"`
	GID   *int   `yaml:"gid"`
	Group string `yaml:"group"`
}

// PrimaryGroup is the gid and the name of the primary group of a, whose name in
// its node's accounts is name.
func (a Account) PrimaryGroup(name string) (int, string) {
	gid := a.UID
	if a.GID != nil {
		gid = *a.GID
	}
	return gid, cmp.Or(a.Group, name)
}

// Dirs are the directories of one machine that bundles are installed in. No default
// stands for one that is not written: what a program keeps is below it, and only its
// user knows which disk that may be on.
type Dirs struct {
	// Host and Container each hold a directory for every service that runs as a
	// process of the machine, or in a container.
	Host      string `yaml:"host"`
	Container string `yaml:"container"`
	// Commands is where ctl link puts commands. Empty is .local/bin in the home of
	// whoever runs it.
	Commands string `yaml:"commands"`
}

// For is the directory that holds one for each service, in a container or not.
func (d Dirs) For(containerised bool) string {
	if containerised {
		return d.Container
	}
	return d.Host
}

// InstallDir is where n installs service when nothing else says, or empty.
func (n Node) InstallDir(containerised bool, service string) string {
	root := n.Dirs.For(containerised)
	if root == "" {
		return ""
	}
	return path.Join(root, service)
}

// HostDir is the directory a process of n that runs service with deploy is installed in,
// and the one of the node it is in when deploy writes none of its own. Both are empty
// when nothing says.
func (n Node) HostDir(service string, deploy map[string]any) (dir, root string, err error) {
	if written, set := deploy["dir"]; set {
		if dir, _ = written.(string); !path.IsAbs(dir) {
			return "", "", fmt.Errorf("dir %v is not an absolute path", written)
		}
		return dir, "", nil
	}
	return n.InstallDir(false, service), n.Dirs.Host, nil
}

// HostAccount is the account of n that deploy has a process of the machine run as,
// and its name. The name is empty when deploy writes none.
func (n Node) HostAccount(deploy map[string]any) (string, Account, error) {
	written, set := deploy["account"]
	if !set {
		return "", Account{}, nil
	}
	name, _ := written.(string)
	a, ok := n.Accounts[name]
	if !ok {
		return "", a, fmt.Errorf("account %v is not in node %s's accounts", written, n.ID)
	}
	return name, a, nil
}
