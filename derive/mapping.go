package derive

import (
	"maps"
	"net"
	"net/netip"
	"slices"

	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

// PublishEverywhere is the address a mapping binds when there is no single
// address to bind: the node is written at a name rather than an address, or
// it is written at nothing at all. A container runtime binds addresses, and
// a name is not one.
const PublishEverywhere = "0.0.0.0"

// PublishLoopback is the address a port entered only from its own node is
// published at. A reverse proxy's backend is that case, and it is the one
// the derivation exists for: published on every interface because someone
// typed it is what a hand-written mapping gets wrong.
const PublishLoopback = "127.0.0.1"

// Mapping is where an instance's port is reached on the machine the process
// runs on: the addresses a container runtime publishes it at, and the
// number, which is the port's own. There is no second number to choose
// from — the program's own configuration is rendered from the same field,
// so a mapping changing it would point at a listener that does not exist.
// See docs/export.md#where-a-containers-ports-are-published.
type Mapping struct {
	// Addresses is every address this port is published at, in the
	// inventory's network preference order, with loopback first when it is
	// among them. It is a list because one port may be reached over more
	// than one network: a machine with a port on each of two segments
	// serves both, and a port reached by a proxy on its own node and by
	// another machine needs loopback as well as the address that machine
	// dials. It is empty for a port entered only from its own container
	// network: nothing on the host dials it.
	Addresses []string
	Number    int
}

// Mappings is the host mapping of each of one instance's ports, by port
// name, or nil for an unknown instance. It is derived
// from `ports` and from the edges already resolved, and never written: a
// port written twice is the second truth this derivation exists to
// remove.
//
// The cases are the ones docs/export.md pins. An edge between two
// instances on one container network asks for nothing: it never reaches the
// host. A port only hops from its own node enter publishes on
// PublishLoopback. A port entered
// from another node publishes on this node's own address, on the network
// that edge resolved. A port no edge enters — one reached from a browser —
// publishes the same way as the second: it is reached from outside, and
// nothing in the inventory says from where. An address that is a name, and
// a node written at no address at all, publish on PublishEverywhere.
//
// A dial counts as an edge does, at the address it resolves to. A program on its
// node's network that a container beside it enters is reached at the gateway of
// that container's network.
//
// It answers for every instance, whatever runs it. With a network of its own,
// what runs it publishes the port at these addresses; on its node's network, the
// program listens at them itself: see Listens.
func (m *Model) Mappings(instance string) map[string]Mapping {
	g := m.g
	if proc, _, ok := g.Process(instance, resolve.SkipBroken); ok {
		if len(proc.Ports) == 0 {
			return nil
		}
		out := map[string]Mapping{}
		for _, member := range proc.Members {
			maps.Copy(out, m.Mappings(member))
		}
		return out
	}
	inst, node, ok := g.Program(instance, resolve.SkipBroken)
	if !ok || len(inst.Ports) == 0 {
		return nil
	}

	nodeOf := m.exportNodes()
	out := make(map[string]Mapping, len(inst.Ports))
	for name, port := range inst.Ports {
		out[name] = Mapping{Addresses: m.mappingAddresses(*inst, node, name, nodeOf), Number: port.Number}
	}
	return out
}

// exportNodes is which node an edge out of a file written for a person leaves
// from: the device. An edge between two hops leaves from the hop's own instance. A
// file a person carries has no node at all, and is another machine by definition.
func (m *Model) exportNodes() map[string]string {
	out := map[string]string{}
	for _, ci := range m.exportInstances {
		out[ci.ID] = ci.Node
	}
	return out
}

func (m *Model) mappingAddresses(inst inventory.Program, node inventory.Node, name string, nodeOf map[string]string) []string {
	addresses, entered := m.callerAddresses(inst, node, name, nodeOf)
	// A route starting at this port is entered from outside, whatever
	// else enters it: a web interface behind a proxy beside it, kept
	// reachable directly as well, is dialled at loopback by the proxy
	// and at this node's address by a browser the route leaves
	// unmodelled. A port nothing enters is reached from outside as well,
	// except on a container that is a member of a network: outside reaches
	// that one at its own address.
	scopes, entrance := m.entranceScopes(inst.ID, name)
	if entrance || !entered && len(inst.Networks) == 0 {
		addresses = append(addresses, outsideAddresses(m.g.Inventory(), inst, node, scopes)...)
	}
	return collapse(addresses)
}

// CallerAddresses is every address of its own node at which the callers the
// inventory knows reach a port of instance: loopback, the gateways of container
// networks, then the node's networks. Unlike Mappings it leaves out who may come
// from outside.
func (m *Model) CallerAddresses(instance, port string) []string {
	if proc, _, ok := m.g.Process(instance, resolve.SkipBroken); ok {
		// Its members' port names are distinct.
		for _, member := range proc.Members {
			if addresses := m.CallerAddresses(member, port); len(addresses) > 0 {
				return addresses
			}
		}
		return nil
	}
	inst, node, ok := m.g.Program(instance, resolve.SkipBroken)
	if !ok {
		return nil
	}
	addresses, _ := m.callerAddresses(*inst, node, port, m.exportNodes())
	return collapse(addresses)
}

// BindMisses is the CallerAddresses of a port of instance that the bind it writes
// leaves out: none without a bind, on every interface, or in a container with a
// network of its own. A node's address on a network may be one its machine does not
// hold, behind a translation, so of those only a loopback bind is known to miss.
func (m *Model) BindMisses(instance, port string) []string {
	program, node, ok := m.g.Program(instance, resolve.SkipBroken)
	if !ok || !program.OnNodeNetwork() {
		return nil
	}
	bind, err := netip.ParseAddr(program.Bind)
	if err != nil || bind.IsUnspecified() {
		return nil
	}
	bind = bind.Unmap()
	return slices.DeleteFunc(m.CallerAddresses(instance, port), func(address string) bool {
		ip, err := netip.ParseAddr(address)
		if err != nil || ip == bind {
			return true
		}
		held := ip.IsLoopback() || len(node.GatewaysAt(address)) > 0
		return !held && !bind.IsLoopback()
	})
}

// callerAddresses is CallerAddresses before they are collapsed, and whether
// anything enters the port at all: a caller on a container network they share
// does, and asks for no address.
func (m *Model) callerAddresses(inst inventory.Program, node inventory.Node, name string, nodeOf map[string]string) ([]string, bool) {
	entered := false
	// Where callers on its own node dial, and over which networks others do.
	// The two are independent: a port a local proxy dials and another machine
	// dials is reached at loopback and at this node's address, and publishing
	// only one of them leaves the other end dialling a number nothing published.
	local, networks := map[string]bool{}, map[string]bool{}
	for _, e := range m.edges {
		if e.To.Instance != inst.ID || e.To.Port != name {
			continue
		}
		entered = true
		// An edge inside one container network never reaches the
		// host, so it asks nothing of the mapping.
		if e.Container != "" {
			continue
		}
		// What matters is who dials: for an edge riding a link that is
		// the link's far end, on this node, not the route's From.
		dialer := e.DialerOr()
		at, derived := nodeOf[dialer]
		if !derived {
			_, n, _ := m.g.Program(dialer, resolve.SkipBroken)
			at = n.ID
		}
		if at == node.ID {
			local[e.Address] = true
			continue
		}
		networks[e.Network] = true
	}
	// A link's to port is entered from the other node, over the network
	// the link resolved on, as a route's entrance is.
	for _, l := range m.links {
		if l.To.Instance == inst.ID && l.To.Port == name {
			entered = true
			networks[l.Network] = true
		}
	}
	if m.dialledAt(inst, node, name, local) {
		entered = true
	}

	var addresses []string
	if local[PublishLoopback] {
		addresses = append(addresses, PublishLoopback)
	}
	for _, c := range node.GatewaysAt(slices.Collect(maps.Keys(local))...) {
		addresses = append(addresses, c.Gateway)
	}
	for _, network := range networkOrder(m.g.Inventory()) {
		if networks[network] {
			addresses = append(addresses, bindable(node.Networks[network]))
		}
	}
	return addresses, entered
}

// dialledAt adds to local each address at which a program of its own node dials
// a port of inst off any route, and reports whether one does.
func (m *Model) dialledAt(inst inventory.Program, node inventory.Node, name string, local map[string]bool) bool {
	want := resolve.Hop{Instance: inst.ID, Port: name}
	dialled := false
	for caller, dials := range m.dials {
		if !slices.Contains(slices.Collect(maps.Values(dials)), want) {
			continue
		}
		from, fromNode, ok := m.g.Program(caller, resolve.SkipBroken)
		if !ok || fromNode.ID != node.ID {
			continue // validation reports a dial to another node.
		}
		dialled = true
		address, _, container, err := resolveEndpoint(*from, node, inst, node, nil, "")
		if err == nil && container == "" {
			local[address] = true
		}
	}
	return dialled
}

// GatewayNetworks is the container networks of its node at whose gateway a port
// of instance is reached: it joins none of them, and each has to be there
// before it can listen.
func (m *Model) GatewayNetworks(instance string) []inventory.ContainerNetwork {
	program, node, ok := m.g.Program(instance, resolve.SkipBroken)
	if !ok || !program.OnNodeNetwork() {
		return nil
	}
	var addresses []string
	for _, mapping := range m.Mappings(instance) {
		addresses = append(addresses, mapping.Addresses...)
	}
	return node.GatewaysAt(addresses...)
}

// NodeGateway is the gateway at which program, a container with a network of its
// own, reaches a program on its node's network, on a route or by a dial, its
// members' included; empty when it reaches none.
func (m *Model) NodeGateway(program string) string {
	container, node, ok := m.g.Program(program, resolve.SkipBroken)
	if !ok || container.OnNodeNetwork() {
		return ""
	}
	reaches := func(from, to string) bool {
		runner, _, ok := m.g.Runner(from, resolve.SkipBroken)
		if !ok || runner.ID != program {
			return false
		}
		target, at, ok := m.g.Program(to, resolve.SkipBroken)
		return ok && at.ID == node.ID && target.OnNodeNetwork()
	}
	found := slices.ContainsFunc(m.edges, func(e Edge) bool { return reaches(e.DialerOr(), e.To.Instance) })
	for from, dials := range m.dials {
		for _, hop := range dials {
			found = found || reaches(from, hop.Instance)
		}
	}
	if !found {
		return ""
	}
	gateway, _ := node.HostGateway(*container) // without one, the address is reported as an error.
	return gateway
}

// Listens is the addresses instance itself listens at on port, or nil for a port
// it does not have. With a network of its own that is every interface: whatever
// runs it publishes Mappings. On its node's network it is the bind it writes, or
// else the addresses the port is reached at.
func (m *Model) Listens(instance, port string) []string {
	program, _, ok := m.g.Program(instance, resolve.SkipBroken)
	if !ok {
		return nil
	}
	if _, ok := program.Ports[port]; !ok {
		return nil
	}
	switch {
	case !program.OnNodeNetwork():
		return []string{inventory.ContainerBind}
	case program.Bind != "":
		return []string{program.Bind}
	default:
		return m.Mappings(instance)[port].Addresses
	}
}

func outsideAddresses(inv *inventory.Root, inst inventory.Program, node inventory.Node, scopes map[string]bool) []string {
	var addresses []string
	// No edge chose a network for the way in from outside. A route
	// written under a scope says where its clients are: a network
	// publishes on this node's address there, the node itself on
	// loopback, and a container network this instance joins on
	// nothing: its clients are on that bridge, behind a router
	// there, and never reach the host. Otherwise every network this
	// node answers on. A top-level route among them still needs a host
	// address: with none on any network, the port publishes everywhere.
	outside := 0
	hostAddresses := 0
	if scopes[node.ID] {
		addresses = append(addresses, PublishLoopback)
		outside++
	}
	for scope := range scopes {
		if _, joined := inst.Containers[scope]; joined && scope != "" {
			outside++
		}
	}
	for _, network := range networkOrder(inv) {
		if len(scopes) > 0 && !scopes[""] && !scopes[network] {
			continue
		}
		if address, ok := node.Networks[network]; ok {
			addresses = append(addresses, bindable(address))
			hostAddresses++
			outside++
		}
	}
	if outside == 0 || scopes[""] && hostAddresses == 0 {
		// A node written at no address at all, reached from
		// outside: there is no interface to name, and publishing
		// nothing would render a container nobody can reach.
		addresses = append(addresses, PublishEverywhere)
	}
	return addresses
}

// collapse is the addresses a port actually binds: PublishEverywhere alone
// when it is among them, since it already covers every interface and a
// second bind on one of them would fail; IPs normalized, deduplicated and in the
// order given otherwise; and nothing when nothing asked for an address,
// which is a port entered only from its own container network.
func collapse(addresses []string) []string {
	out := make([]string, 0, len(addresses))
	seen := map[string]bool{}
	for _, address := range addresses {
		if ip, err := netip.ParseAddr(address); err == nil {
			address = ip.Unmap().String()
		}
		if address == PublishEverywhere {
			return []string{PublishEverywhere}
		}
		if seen[address] {
			continue
		}
		seen[address] = true
		out = append(out, address)
	}
	return out
}

// bindable is an address a container runtime can bind, or PublishEverywhere
// when what the node is written at is a name — or nothing.
func bindable(address string) string {
	if net.ParseIP(address) == nil {
		return PublishEverywhere
	}
	return address
}

// networkOrder is networks.yaml's order with the universal network after
// it, which is how resolveAddress reads it too.
func networkOrder(inv *inventory.Root) []string {
	order := inv.Networks
	if inv.Universal != "" && !slices.Contains(order, inv.Universal) {
		order = append(append([]string{}, order...), inv.Universal)
	}
	return order
}

// entranceScopes is the scopes of every route whose first hop is this
// instance's port — a route entered from outside at it — and whether there is
// one. The empty scope is a top-level route, reachable wherever the node is.
func (m *Model) entranceScopes(instance, port string) (map[string]bool, bool) {
	g := m.g
	owner := instance
	if m.proxySource(instance) != instance {
		owner = m.siteOwner(instance, port)
	}
	want := resolve.Hop{Instance: owner, Port: port}
	scopes := map[string]bool{}
	for name := range g.Inventory().Routes {
		entry, _ := g.Entry(name)
		if entry == want {
			for _, scope := range m.entryScopes(instance, name) {
				scopes[scope.Name] = true
			}
		}
	}
	return scopes, len(scopes) > 0
}

// Holds is the addresses of its node that port of instance takes for itself, so
// that no other program can listen there. "" stands for a bind that is not written,
// whose default is the service's to say; a program known to be dialled at an address
// takes that one too.
func (m *Model) Holds(instance, port string) []string {
	program, _, ok := m.g.Program(instance, resolve.SkipBroken)
	switch {
	case !ok:
		return nil
	case !program.OnNodeNetwork():
		return m.Mappings(instance)[port].Addresses
	case program.Bind != "":
		return []string{program.Bind}
	case program.Containerised():
		return append([]string{""}, m.Listens(instance, port)...)
	default:
		return append([]string{""}, m.CallerAddresses(instance, port)...)
	}
}
