package derive

import (
	"fmt"
	"maps"
	"slices"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

type userRoute struct {
	key, name, service string
	user               inventory.User
	manifest           confgen.Manifest
	entry, terminal    resolve.Hop
	entryNode          inventory.Node
	port               int
}

func (m *Model) deriveExports(terminals map[string][]resolve.Hop) ([]userRoute, error) {
	g := m.g
	inv := g.Inventory()
	nodes := map[string]inventory.Node{}
	for _, n := range inv.Nodes {
		if n.Broken == "" {
			nodes[n.ID] = n
		}
	}
	var users []userRoute
	for _, key := range slices.Sorted(maps.Keys(inv.Users)) {
		user := inv.Users[key]
		routeNames := slices.Clone(user.Access)
		slices.Sort(routeNames)
		for _, name := range routeNames {
			if _, origin := g.Origin(name); origin {
				continue
			}
			routeHops := g.Hops(name)
			if len(routeHops) == 0 {
				continue
			}
			if err := g.RouteError(name); err != nil {
				return nil, err
			}
			entryHop := routeHops[0]
			entry, entryNode, ok := g.Program(entryHop.Instance, resolve.SkipBroken)
			if !ok {
				continue
			}
			terminalHop := terminals[name][0]
			terminal, _, ok := g.Program(terminalHop.Instance, resolve.SkipBroken)
			if !ok {
				continue
			}
			manifest, ok := m.manifests[terminal.Service]
			if !ok {
				continue
			}
			route := userRoute{key: key, name: name, service: terminal.Service, user: user, manifest: manifest,
				entry: entryHop, terminal: terminalHop, entryNode: entryNode, port: entry.Ports[entryHop.Port].Number}
			if err := m.deriveUserExports(route, nodes); err != nil {
				return nil, err
			}
			users = append(users, route)
		}
	}
	return users, nil
}

// userAccess grants each credential a users.yaml access opens, once per
// export instance that carries it.
type userAccess struct{}

func (userAccess) grantAccess(m *Model, in accessInput) {
	for _, route := range in.users {
		for _, credential := range route.user.CredentialNames() {
			if route.user.OpensRoute(credential, route.name) {
				principal := credentialPrincipal(route.user, route.key, credential, route.manifest)
				for _, from := range m.exportsOn(route, credential) {
					m.grant(principal, route.terminal.Instance, route.terminal.Port,
						Source{Kind: SourceRouteUser, Name: route.name, From: from})
				}
			}
		}
	}
}

// exportsOn lists the export instances that carry credential onto the
// route, or one empty ID when none does: the access exists either way.
func (m *Model) exportsOn(route userRoute, credential string) []string {
	var ids []string
	for _, e := range m.exportInstances {
		if e.User == route.key && e.Credential == credential && slices.Contains(e.Routes, route.name) {
			ids = append(ids, e.ID)
		}
	}
	if len(ids) == 0 {
		return []string{""}
	}
	return ids
}

func (m *Model) deriveUserExports(r userRoute, nodes map[string]inventory.Node) error {
	key, routeName, user := r.key, r.name, r.user
	var ownedNodeIDs []string
	for id, n := range nodes {
		if n.Owner == key {
			ownedNodeIDs = append(ownedNodeIDs, id)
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
		for _, use := range usesOf(n) {
			if len(use.access) > 0 && !slices.Contains(use.access, routeName) {
				continue
			}
			if err := m.deriveDeviceExport(r, n, use); err != nil {
				return err
			}
		}
	}
	return m.deriveCarriedExports(r)
}

func (m *Model) deriveDeviceExport(r userRoute, n inventory.Node, use use) error {
	nodeID, key, routeName, credential := n.ID, r.key, r.name, n.CredentialOr()
	g := m.g
	// A profile that runs a program is that one process:
	// one instance of the program's service, whose
	// upstreams are every route it opens, each an edge.
	// The program's own service renders its configuration;
	// the terminal's exports are for files a person carries.
	if use.runs != "" {
		derivedID := nodeID + "-" + use.profile
		found := false
		for i := range m.exportInstances {
			if m.exportInstances[i].ID == derivedID {
				m.exportInstances[i].Routes = append(m.exportInstances[i].Routes, routeName)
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
			m.exportInstances = append(m.exportInstances, ci)
		}
		return m.addExportEdge(r, derivedID, nodeID, n)
	}
	for _, export := range narrowExports(r.manifest.Exports, use.export) {
		derivedID := nodeID + "-" + inventory.FlatID(routeName) + "-" + r.service + "-" + export
		if use.profile != "" {
			derivedID += "-" + use.profile
		}
		ci := ExportInstance{
			ID: derivedID, Node: nodeID, User: key, Credential: credential,
			Service: r.service, Export: export, Routes: []string{routeName},
			Profile: use.profile, Values: use.values,
		}
		if override := exportOverride(g, n.ID, derivedID); override != nil {
			ci.Ports, ci.Bind = override.Ports, override.Bind
			ci.Values = overlay(override.Values, use.values)
		}
		m.exportInstances = append(m.exportInstances, ci)

		if err := m.addExportEdge(r, derivedID, nodeID, n); err != nil {
			return err
		}
	}
	return nil
}

func (m *Model) deriveCarriedExports(r userRoute) error {
	user, key, routeName := r.user, r.key, r.name
	username := user.UsernameOr(key)
	// A credential no device names is one the person carries
	// themselves — the laptop at hand, a machine this inventory does
	// not model — so its file is written for the person rather than
	// for a device. Someone with no device file at all is this case
	// for every credential they keep, which is why it needs no rule
	// of its own. With no node to carry an `export`, the person's
	// own narrows in a device's place.
	for _, credential := range m.CarriedCredentials(key) {
		if !user.OpensRoute(credential, routeName) {
			continue
		}
		for _, export := range narrowExports(r.manifest.Exports, user.Export) {
			id := username + "-" + credential + "-" + inventory.FlatID(routeName) + "-" + r.service + "-" + export
			m.exportInstances = append(m.exportInstances, ExportInstance{
				ID:         id,
				User:       key,
				Credential: credential,
				Service:    r.service,
				Export:     export,
				Routes:     []string{routeName},
			})
			// A file not tied to a device reaches the universal
			// network and the networks its credential names in
			// `reaches` — resolve as if dialing from a node that
			// reaches only those.
			carrier := inventory.Node{Reaches: user.Credentials[credential].Reaches}
			if err := m.addExportEdge(r, id, key, carrier); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *Model) addExportEdge(r userRoute, id, owner string, carrier inventory.Node) error {
	inv := m.g.Inventory()
	address, network, err := resolveAddress(carrier, r.entryNode, inv.Networks, inv.Universal)
	if err != nil {
		return fmt.Errorf("derive: route %q for %s: %w", r.name, owner, err)
	}
	m.edges = append(m.edges, Edge{
		Route: r.name, FromInstance: id, To: r.entry, Terminal: r.terminal,
		Address: address, Network: network, Port: r.port,
	})
	return nil
}

// ArtifactTarget selects a personal export or one for this exact device.
// Binding a file never creates access or transfers another device's grant.
func (m *Model) ArtifactTarget(node string, ref inventory.ArtifactExport) (string, error) {
	if ref.User == "" || ref.Export == "" {
		return "", fmt.Errorf("both user and export are required")
	}
	var id string
	for _, e := range m.exportInstances {
		if e.User != ref.User || e.Export != ref.Export || (e.Node != "" && e.Node != node) {
			continue
		}
		if id != "" {
			return "", fmt.Errorf("ambiguous export %q for user %q", ref.Export, ref.User)
		}
		id = e.ID
	}
	if id == "" {
		return "", fmt.Errorf("no matching export %q for user %q", ref.Export, ref.User)
	}
	return id, nil
}
