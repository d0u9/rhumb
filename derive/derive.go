// Package derive computes everything docs/inventory.md says is
// derived, never written by hand: export instances, edges between hops with
// their resolved addresses, grants and per-port principal tables. It is a
// pure function of a resolved inventory and the service manifests
// its routes' entry hops name — it touches no filesystem itself.
// UpstreamGrant answers which credential an edge uses; DialGrant answers
// which account an instance holds on a port it dials.
//
// The rules are in docs/inventory.md#what-is-derived and
// docs/inventory.md#networks-and-how-an-address-is-chosen.
package derive

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

// PrincipalKind is what kind of thing a Principal is, per
// docs/inventory.md#the-model.
type PrincipalKind string

const (
	// PrincipalUser is one of a person's credentials. It is not a device:
	// how many credentials someone keeps is theirs to decide, and two of
	// their devices naming one credential hold one secret between them.
	PrincipalUser PrincipalKind = "user"
	// PrincipalInstance is an instance relaying through a hop.
	PrincipalInstance PrincipalKind = "instance"
)

// Principal is whatever holds a grant: a managed device (its node), an
// unmanaged user, or an upstream instance relaying for a non-terminal hop.
type Principal struct {
	Kind PrincipalKind
	// ID identifies the principal for deduplication: "<user>/<credential>"
	// for a person's credential, or an instance ID.
	ID string
	// Name is the account name a server-side render sees, per
	// docs/inventory.md#managed-and-unmanaged-devices.
	Name string
	// Group is whose this principal is: the node group for a device or for
	// an instance relaying through, the user's own key for an unmanaged
	// user. Slot is what it is called inside that group: the device, the
	// relaying instance, or inventory.DefaultCredential for an unmanaged user,
	// who has no device file. Together they are the credential's place in
	// the secrets tree, and they are a pair for every kind of principal.
	Group string
	Slot  string
}

// Grant is one credential a principal needs for one port of one instance.
type Grant struct {
	Principal Principal
	Instance  string
	Port      string
}

// ExportInstance is one file written out for a person: one credential of
// theirs, one route, one way of writing it. It is not a deployment — nothing
// runs a share URI, and the program that reads a JSON configuration runs on a
// machine this inventory does not model.
type ExportInstance struct {
	// ID is "<node>-<route>-<service>-<export>" for a device,
	// "<node>-<route>-<service>-<export>-<profile>" for one of a device's
	// profiles, and
	// "<username>-<credential>-<route>-<service>-<export>" for a person with
	// no device file. The service is in the name because an export's name is
	// unique only within its service: two services each offering a "link"
	// would otherwise write one file over the other.
	ID string
	// Node is the owning node's ID, empty for an unmanaged user (who has no
	// node file). User is the owning user's map key, set for both: for a
	// managed device it is the node's owner.
	Node string
	User string
	// Export is how this file is written: one of the ways the entry hop's
	// service offers, narrowed by the device's `export` when it names one.
	// Service is that entry hop's service, which is what decides which
	// export directory the name refers to.
	Service string
	Export  string
	// Routes are the routes this instance's upstreams are: one for a file
	// a person carries, and every route a profile's access opens for a
	// profile that runs a program, which is one process over all of them.
	Routes []string
	// Credential is the owner's credential this instance authenticates
	// with. Two devices may name the same one.
	Credential string
	// Profile is the device profile this file was written out for, empty
	// for a device with none and for a file a person carries.
	Profile string
	// Ports, Bind and Values come from an authored override with the same
	// ID, on the same node, if one exists — a derived instance has none of
	// them by default. Values start from the profile's own, and an
	// override's win over them key by key. See
	// docs/inventory.md#what-is-derived.
	Ports  inventory.Ports
	Bind   string
	Values map[string]any
}

// Edge is one resolved hop-to-hop connection: either between two adjacent
// hops of a route, or from an export instance to the route's entry hop.
type Edge struct {
	// upstreamGrant is bound from the generated grants after deduplication.
	upstreamGrant *Grant
	Route         string
	// From is the empty resolve.Hop for the edge out of an export instance;
	// FromInstance names it instead.
	From         resolve.Hop
	FromInstance string
	To           resolve.Hop
	// Address is the address the From side dials, per
	// docs/inventory.md#networks-and-how-an-address-is-chosen.
	Address string
	// Network is the network Address is on, or empty when the two ends share
	// a node.
	Network string
	// Container is the container network both ends are on, when they share
	// one: Address is then the To instance's name there, and the edge never
	// leaves the network, so it publishes nothing on the host.
	Container string
	// Port is the numeric port the To hop's instance names for To.Port.
	Port int
	// Link names the link this edge rides, when From ends a link whose other
	// end runs on To's node. Dialer is then that other end, the instance that
	// actually dials To, and Address, Network and Container are what it
	// uses. Both are empty for an edge dialled by From itself. See
	// docs/links.md#an-edge-that-rides-a-link.
	Link   string
	Dialer string
	// Terminal is the hop whose credential the From side authenticates
	// against, which is To for every ordinary edge. They differ when To
	// forwards: a relay terminates nothing, so what a client dials and what
	// it authenticates against are two different machines, and the file it
	// is given is built from both. See
	// docs/inventory.md#a-service-that-forwards.
	Terminal resolve.Hop
}

// DialerOr is the instance that dials To: Dialer for an edge riding a link,
// otherwise From's instance, or FromInstance for an export's edge.
func (e Edge) DialerOr() string {
	if e.Dialer != "" {
		return e.Dialer
	}
	if e.From.Instance != "" {
		return e.From.Instance
	}
	return e.FromInstance
}

// Link is one entry of links.yaml, resolved: From dials To at Address on
// Network, as an edge would. See docs/links.md.
type Link struct {
	Name    string
	From    string
	To      resolve.Hop
	Address string
	Network string
	Port    int
}

// LinkMapping is one entrance and target that route traffic crosses a link
// between: the route-side end's port it entered on, and the target the far
// end dials. Two routes sharing a stretch share one mapping, so a program
// asked to open a listener per mapping opens each once.
type LinkMapping struct {
	Link string
	// Key is stable for an entrance and target, for names a template
	// generates, such as an frp proxy's, so that adding a route renames
	// nothing.
	Key       string
	Entrance  resolve.Hop
	Target    resolve.Hop
	Address   string
	Container string
	Port      int
	// Routes is every route using this mapping, sorted.
	Routes []string
}

// Model is everything Derive computes.
type Model struct {
	ExportInstances []ExportInstance
	Edges           []Edge
	// Links is links.yaml resolved, in name order.
	Links []Link
	// LinkMappings is every mapping riding a link, in link then key order.
	LinkMappings []LinkMapping
	// Grants holds one entry per (principal, instance, port). Two routes
	// entering one port do not make two credentials; see dedupeGrants.
	Grants []Grant

	principals map[string]string
	dials      map[string]map[string]resolve.Hop
}

// Principal is the user whose credential an authored instance carries
// upstream, written or derived; false when it dials as itself.
func (m *Model) Principal(instance string) (string, bool) {
	user, ok := m.principals[instance]
	return user, ok
}

// Dials is every dial an instance makes, the ones it writes and the ones
// its service declares, resolved to the hop each reaches.
// A nil model, as validate is given for a root that does not derive,
// has none.
func (m *Model) Dials(instance string) map[string]resolve.Hop {
	if m == nil {
		return nil
	}
	return m.dials[instance]
}

// Principals returns the Grants' principals for one instance's port, sorted
// by Name and deduplicated by (Kind, ID) — the account table one port
// renders.
func (m *Model) Principals(instance, port string) []Principal {
	seen := map[[2]string]bool{}
	var out []Principal
	for _, g := range m.Grants {
		if g.Instance != instance || g.Port != port {
			continue
		}
		key := [2]string{string(g.Principal.Kind), g.Principal.ID}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, g.Principal)
	}
	slices.SortFunc(out, func(a, b Principal) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

// narrowExports is the ways a credential is actually written out: every one
// the service names, or the single one a device asks for. A device asking for
// an export the service does not offer gets nothing rather than a file its
// program cannot read; validate reports it by name.
func narrowExports(exports []string, want string) []string {
	switch {
	case len(exports) == 0, want == inventory.ExportNone:
		return nil
	case want == "":
		return exports
	}
	for _, e := range exports {
		if e == want {
			return []string{e}
		}
	}
	return nil
}

// use is one way a device is written out: the device itself, or one of its
// profiles.
type use struct {
	profile string
	export  string
	values  map[string]any
	access  []string
	runs    string
	bind    string
	ports   inventory.Ports
}

// usesOf is the device itself when it declares no profiles, and each of its
// profiles, in name order, when it does.
func usesOf(n inventory.Node) []use {
	if len(n.Profiles) == 0 {
		return []use{{export: n.Export}}
	}
	out := make([]use, 0, len(n.Profiles))
	for _, name := range n.ProfileNames() {
		p := n.Profiles[name]
		out = append(out, use{profile: name, export: p.Export, values: p.Values, access: p.Access, runs: p.Runs, bind: p.Bind, ports: p.Ports})
	}
	return out
}

// overlay is base with every top-level key of over written onto it, over
// winning. Neither argument is modified.
func overlay(over, base map[string]any) map[string]any {
	if len(base) == 0 {
		return over
	}
	out := make(map[string]any, len(base)+len(over))
	maps.Copy(out, base)
	maps.Copy(out, over)
	return out
}

// terminalHopFrom walks forward from a hop over every instance whose service
// forwards, and answers the first one that terminates: the hop whose account
// table a client reaching this one authenticates against. A chain that
// forwards to its end answers the last hop it walked — nothing terminates it,
// which validate reports as the mistake it is, and deriving something here
// keeps that report reachable.
func terminalHopFrom(hops []resolve.Hop, i int, g *resolve.Graph, manifests map[string]confgen.Manifest) resolve.Hop {
	for i+1 < len(hops) {
		inst, _, ok := routeProgram(g, hops[i].Instance, resolve.SkipBroken)
		if !ok || manifests[inst.Service].Terminates() {
			return hops[i]
		}
		i++
	}
	return hops[i]
}

// forwards reports whether an instance's service moves bytes through without
// terminating them.
func forwards(instance string, g *resolve.Graph, manifests map[string]confgen.Manifest) bool {
	inst, _, ok := routeProgram(g, instance, resolve.SkipBroken)
	if !ok {
		return false
	}
	return manifests[inst.Service].Forwards
}

type instanceRef struct {
	node inventory.Node
	inst inventory.Program
}

// Derive computes export instances, edges and grants from an inventory
// already loaded by inventory.Load, and the service manifests its routes'
// entry hops name, keyed by service name. Only non-broken nodes are
// considered; a broken node's instances are invisible to Derive, the same
// way a broken service is invisible to confgen's own callers.
func Derive(g *resolve.Graph, manifests map[string]confgen.Manifest) (*Model, error) {
	inv := g.Inventory()
	if err := g.IndexError(); err != nil {
		return nil, err
	}
	nodes := map[string]inventory.Node{}
	for _, n := range inv.Nodes {
		if n.Broken == "" {
			nodes[n.ID] = n
		}
	}

	m := &Model{principals: derivePrincipals(g, manifests), dials: deriveDials(g, manifests)}

	links, err := deriveLinks(g, m)
	if err != nil {
		return nil, err
	}

	userKeys := slices.Sorted(maps.Keys(inv.Users))

	for _, key := range userKeys {
		user := inv.Users[key]
		routeNames := slices.Concat(user.Access)
		slices.Sort(routeNames)
		for _, routeName := range routeNames {
			routeHops := g.Hops(routeName)
			if len(routeHops) == 0 {
				continue
			}
			if err := g.RouteError(routeName); err != nil {
				return nil, err
			}
			entryHop := routeHops[0]
			entry, entryNode, ok := routeProgram(g, entryHop.Instance, resolve.SkipBroken)
			if !ok {
				continue
			}
			// What the client dials is the entry hop; what it authenticates
			// against is the first hop that terminates anything. A relay in
			// front of a server is the two being different machines, and
			// the file this person is given is written for the service that
			// ends the chain, in the format that service offers.
			terminalHop := terminalHopFrom(routeHops, 0, g, manifests)
			terminal, _, ok := routeProgram(g, terminalHop.Instance, resolve.SkipBroken)
			if !ok {
				continue
			}
			manifest, ok := manifests[terminal.Service]
			if !ok {
				continue
			}
			// A service with no Exports produces no file for anyone —
			// MicroBin is reached from a browser — but the grant and its
			// secret still exist; only the written files do not.
			exports := manifest.Exports

			username := user.UsernameOr(key)

			// A credential is an account because the person declares it,
			// not because a device happens to name it: how many passwords
			// someone keeps is theirs to decide, and a device chooses among
			// them rather than bringing them into being. So every declared
			// credential is a grant on this route's entry port.
			for _, credential := range user.CredentialNames() {
				// A credential may open fewer routes than the person holds:
				// a laptop's password is revocable on its own, and being
				// able to take it off one line without taking it off the
				// rest is why someone keeps a second one at all.
				if !user.OpensRoute(credential, routeName) {
					continue
				}
				principal := credentialPrincipal(user, key, credential, manifest)
				m.Grants = append(m.Grants, Grant{Principal: principal, Instance: terminalHop.Instance, Port: terminalHop.Port})
			}

			var ownedNodeIDs []string
			usedByADevice := map[string]bool{}
			for id, n := range nodes {
				if n.Owner == key {
					ownedNodeIDs = append(ownedNodeIDs, id)
					usedByADevice[n.CredentialOr()] = true
				}
			}
			slices.Sort(ownedNodeIDs)

			for _, nodeID := range ownedNodeIDs {
				n := nodes[nodeID]
				// A device carries one credential and nothing else, so a
				// route that credential does not open is a route this device
				// cannot take, however the person's own access reads.
				if !user.OpensRoute(n.CredentialOr(), routeName) {
					continue
				}
				// The device does not hold a credential of its own: it
				// names one of its owner's, and two devices naming the
				// same one are one principal with one secret between them.
				credential := n.CredentialOr()

				// docs/inventory.md#which-export-a-person-receives:
				// the service names every way it may be written out, and the
				// node's `export` narrows to one of them; export: none
				// narrows to nothing. A service naming none writes no file,
				// and `export` does not bring one back.
				//
				// One file per device per route per export: two devices
				// sharing a credential still each need their own, because
				// their local ports differ.
				//
				// A device with profiles is written out once per profile
				// instead, each profile narrowing in the device's place.
				for _, use := range usesOf(n) {
					if len(use.access) > 0 && !slices.Contains(use.access, routeName) {
						continue
					}
					// A profile that runs a program is that one process:
					// one instance of the program's service, whose
					// upstreams are every route it opens, each an edge.
					// The program's own service renders its configuration;
					// the terminal's exports are for files a person carries.
					if use.runs != "" {
						derivedID := nodeID + "-" + use.profile
						found := false
						for i := range m.ExportInstances {
							if m.ExportInstances[i].ID == derivedID {
								m.ExportInstances[i].Routes = append(m.ExportInstances[i].Routes, routeName)
								found = true
							}
						}
						if !found {
							ci := ExportInstance{
								ID: derivedID, Node: nodeID, User: key, Credential: credential,
								Service: use.runs, Routes: []string{routeName},
								Profile: use.profile, Values: use.values,
								Ports: use.ports, Bind: use.bind,
							}
							if override := exportOverride(g, n.ID, derivedID); override != nil {
								ci.Ports, ci.Bind = override.Ports, override.Bind
								ci.Values = overlay(override.Values, use.values)
							}
							m.ExportInstances = append(m.ExportInstances, ci)
						}
						address, network, err := resolveAddress(n, entryNode, inv.Networks, inv.Universal)
						if err != nil {
							return nil, fmt.Errorf("derive: route %q for %s: %w", routeName, nodeID, err)
						}
						m.Edges = append(m.Edges, Edge{
							Route: routeName, FromInstance: derivedID, To: entryHop, Terminal: terminalHop,
							Address: address, Network: network, Port: entry.Ports[entryHop.Port].Number,
						})
						continue
					}
					for _, export := range narrowExports(exports, use.export) {
						derivedID := nodeID + "-" + inventory.FlatID(routeName) + "-" + terminal.Service + "-" + export
						if use.profile != "" {
							derivedID += "-" + use.profile
						}
						ci := ExportInstance{
							ID: derivedID, Node: nodeID, User: key, Credential: credential,
							Service: terminal.Service, Export: export, Routes: []string{routeName},
							Profile: use.profile, Values: use.values,
						}
						if override := exportOverride(g, n.ID, derivedID); override != nil {
							ci.Ports, ci.Bind = override.Ports, override.Bind
							ci.Values = overlay(override.Values, use.values)
						}
						m.ExportInstances = append(m.ExportInstances, ci)

						address, network, err := resolveAddress(n, entryNode, inv.Networks, inv.Universal)
						if err != nil {
							return nil, fmt.Errorf("derive: route %q for %s: %w", routeName, nodeID, err)
						}
						m.Edges = append(m.Edges, Edge{
							Route:        routeName,
							FromInstance: derivedID,
							To:           entryHop,
							Terminal:     terminalHop,
							Address:      address,
							Network:      network,
							Port:         entry.Ports[entryHop.Port].Number,
						})
					}
				}
			}

			// A credential no device names is one the person carries
			// themselves — the laptop at hand, a machine this inventory does
			// not model — so its file is written for the person rather than
			// for a device. Someone with no device file at all is this case
			// for every credential they keep, which is why it needs no rule
			// of its own. With no node to carry an `export`, the person's
			// own narrows in a device's place.
			for _, credential := range user.CredentialNames() {
				if usedByADevice[credential] {
					continue
				}
				if !user.OpensRoute(credential, routeName) {
					continue
				}
				for _, export := range narrowExports(exports, user.Export) {
					id := username + "-" + credential + "-" + inventory.FlatID(routeName) + "-" + terminal.Service + "-" + export
					m.ExportInstances = append(m.ExportInstances, ExportInstance{
						ID:         id,
						User:       key,
						Credential: credential,
						Service:    terminal.Service,
						Export:     export,
						Routes:     []string{routeName},
					})
					// A file not tied to a device reaches the universal
					// network and the networks its credential names in
					// `reaches` — resolve as if dialing from a node that
					// reaches only those.
					carrier := inventory.Node{Reaches: user.Credentials[credential].Reaches}
					address, network, err := resolveAddress(carrier, entryNode, inv.Networks, inv.Universal)
					if err != nil {
						return nil, fmt.Errorf("derive: route %q for %s: %w", routeName, key, err)
					}
					m.Edges = append(m.Edges, Edge{
						Route:        routeName,
						FromInstance: id,
						To:           entryHop,
						Terminal:     terminalHop,
						Address:      address,
						Network:      network,
						Port:         entry.Ports[entryHop.Port].Number,
					})
				}
			}
		}
	}

	routeNames := slices.Sorted(maps.Keys(inv.Routes))

	for _, routeName := range routeNames {
		hops := g.Hops(routeName)
		if err := g.RouteError(routeName); err != nil {
			return nil, err
		}
		for i := 0; i+1 < len(hops); i++ {
			if err := g.EdgeError(routeName, i); err != nil {
				return nil, err
			}
			from, fromNode, _ := routeProgram(g, hops[i].Instance, resolve.SkipBroken)
			to, toNode, _ := routeProgram(g, hops[i+1].Instance, resolve.SkipBroken)
			port := to.Ports[hops[i+1].Port]
			link, far, err := links.riding(hops[i].Instance, toNode.ID, g)
			if err != nil {
				return nil, fmt.Errorf("derive: route %q: %w", routeName, err)
			}
			dialer, dialerNode := *from, fromNode
			if link != "" {
				dialer, dialerNode = far.inst, far.node
			}
			var address, network, container string
			if dialer.ID == to.ID {
				address = "127.0.0.1"
			} else {
				address, network, container, err = resolveEndpoint(dialer, dialerNode, *to, toNode, inv.Networks, inv.Universal)
				if err != nil {
					return nil, fmt.Errorf("derive: route %q: %w", routeName, err)
				}
			}

			terminal := terminalHopFrom(hops, i+1, g, manifests)
			edge := Edge{
				Route: routeName, From: hops[i], To: hops[i+1], Terminal: terminal,
				Address: address, Network: network, Container: container, Port: port.Number,
			}
			if link != "" {
				edge.Link, edge.Dialer = link, far.inst.ID
				m.addLinkMapping(edge)
			}
			m.Edges = append(m.Edges, edge)
			// A forwarder holds no credential: it never reads what passes
			// through it, so there is nothing for it to authenticate with.
			// The grant belongs to whatever dials into it, against the hop
			// that terminates the chain.
			if forwards(hops[i].Instance, g, manifests) {
				continue
			}
			var terminalService string
			if inst, _, ok := routeProgram(g, terminal.Instance, resolve.SkipBroken); ok {
				terminalService = inst.Service
			}
			m.Grants = append(m.Grants, Grant{
				Principal: upstreamPrincipal(g, m, *from, manifests[terminalService]),
				Instance:  terminal.Instance,
				Port:      terminal.Port,
			})
		}
	}

	dialGrants(g, manifests, m)
	m.Grants = dedupeGrants(m.Grants)
	m.bindUpstreamGrants(g, manifests)
	slices.SortStableFunc(m.LinkMappings, func(a, b LinkMapping) int {
		return cmp.Or(cmp.Compare(a.Link, b.Link), cmp.Compare(a.Key, b.Key))
	})
	return m, nil
}

// exportOverride finds a pinned export on its owning node. Direct inventory
// callers can supply local IDs, whereas inventory.Load qualifies them.
func exportOverride(g *resolve.Graph, node, id string) *inventory.Override {
	override, owner, ok := g.Override(node+inventory.QualifiedSep+id, resolve.SkipBroken)
	if !ok {
		override, owner, ok = g.Override(id, resolve.SkipBroken)
	}
	if ok && owner.ID == node {
		return override
	}
	return nil
}

// ProgramAt reads the runtime shared by instances and declared processes.
func ProgramAt(g *resolve.Graph, id string, policy resolve.BrokenPolicy) (*inventory.Program, inventory.Node, bool) {
	if inst, node, ok := g.Instance(id, policy); ok {
		return &inst.Program, node, true
	}
	if proc, node, ok := g.Process(id, policy); ok && proc.HasService() {
		return &proc.Program, node, true
	}
	return nil, inventory.Node{}, false
}

func routeProgram(g *resolve.Graph, id string, policy resolve.BrokenPolicy) (*inventory.Program, inventory.Node, bool) {
	if p, node, ok := ProgramAt(g, id, policy); ok {
		return p, node, true
	}
	if o, node, ok := g.Override(id, policy); ok {
		p := o.Pinned()
		return &p, node, true
	}
	if p, node, ok := g.Process(id, policy); ok {
		return &p.Program, node, true
	}
	return nil, inventory.Node{}, false
}

// upstreamPrincipal is the account an authored instance uses at its next
// terminating hop. Ordinarily the instance owns that account. A principal
// binding instead selects an already-authorised user's default credential;
// validation reports an unknown or unauthorised name, while this safe fallback
// keeps derivation available so the full check report can still be produced.
func upstreamPrincipal(g *resolve.Graph, m *Model, inst inventory.Program, terminal confgen.Manifest) Principal {
	if name, ok := m.Principal(inst.ID); ok {
		if user, ok := g.Inventory().Users[name]; ok {
			return credentialPrincipal(user, name, inventory.DefaultCredential, terminal)
		}
	}
	return Principal{
		Kind: PrincipalInstance, ID: inst.ID, Name: inventory.FlatID(inst.ID),
		Group: inventory.FlatID(inst.ID), Slot: inventory.DefaultCredential,
	}
}

// dedupeGrants keeps one grant per (principal, instance, port), which is
// what docs/inventory.md#what-is-derived states a grant is: one
// credential for one party to reach one port. Two routes entering the same
// port produce the pair twice — the person picks one route or the other and
// connects with the same credential either way — and a caller counting the
// list would otherwise report one credential as two.
func dedupeGrants(grants []Grant) []Grant {
	seen := map[[4]string]bool{}
	out := grants[:0]
	for _, g := range grants {
		key := [4]string{string(g.Principal.Kind), g.Principal.ID, g.Instance, g.Port}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, g)
	}
	return out
}

// resolveAddress is docs/inventory.md's address rule: the same
// node dials loopback; otherwise the downstream's address is used on the
// first network, in networkPref's preference order, that the downstream has
// an address on and the upstream can reach. The rule is one-directional —
// only the downstream needs to be reachable — so a node behind NAT with no
// address anywhere can still dial out. universal is networks.yaml's
// `universal` key: the one network every node reaches without saying so, or
// empty if none is. The network the address was found on is returned with
// it, empty for loopback.
func resolveAddress(from, to inventory.Node, networkPref []string, universal string) (address, network string, err error) {
	if from.ID == to.ID {
		return "127.0.0.1", "", nil
	}

	pref := networkPref
	if universal != "" && !slices.Contains(pref, universal) {
		pref = append(append([]string{}, pref...), universal)
	}

	for _, network := range pref {
		addr, hasAddr := to.Networks[network]
		if !hasAddr {
			continue
		}
		if !reaches(from, network, universal) {
			continue
		}
		return addr, network, nil
	}
	return "", "", fmt.Errorf("%s and %s share no reachable network (%s reaches %s, %s reaches %s)",
		from.ID, to.ID, from.ID, strings.Join(reachSet(from, pref, universal), ", "), to.ID, strings.Join(reachSet(to, pref, universal), ", "))
}

// reaches reports whether node can open a connection on network: it has an
// address there, it is named in Reaches, or network is universal, which
// every node reaches implicitly.
func reaches(node inventory.Node, network, universal string) bool {
	if universal != "" && network == universal {
		return true
	}
	if _, ok := node.Networks[network]; ok {
		return true
	}
	return slices.Contains(node.Reaches, network)
}

func reachSet(node inventory.Node, networks []string, universal string) []string {
	var out []string
	for _, n := range networks {
		if reaches(node, n, universal) {
			out = append(out, n)
		}
	}
	return out
}

// accountName is what the service a grant terminates at calls this
// credential's account. It is the service's to say because it is the
// service's account table: most name one account per credential, and one
// whose accounts are POSIX users names them after the person. Which secret
// the account holds does not change with it — the path is the credential's
// either way.
func accountName(user inventory.User, key, credential string, terminal confgen.Manifest) string {
	if terminal.NamesAccountsByPerson() {
		return user.UsernameOr(key)
	}
	return user.Account(key, credential)
}

// credentialPrincipal is the identity used both when granting a user's
// credential and when selecting that credential for a derived export edge.
func credentialPrincipal(user inventory.User, key, credential string, terminal confgen.Manifest) Principal {
	return Principal{Kind: PrincipalUser, ID: key + "/" + credential,
		Name: accountName(user, key, credential, terminal), Group: key, Slot: credential}
}
