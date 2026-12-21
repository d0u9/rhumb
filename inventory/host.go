package inventory

import (
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/d0u9/rhumb/diag"
)

// Interface is a stable inventory identity, not an operating-system name.
type Interface struct {
	MAC       string                      `yaml:"mac,omitempty"`
	Addresses map[string]InterfaceAddress `yaml:"addresses,omitempty"`
}

type InterfaceAddress struct {
	Network         string `yaml:"network"`
	IP              string `yaml:"ip"`
	DHCPReservation bool   `yaml:"dhcp_reservation,omitempty"`
}

type AddressRef struct {
	Interface string `yaml:"interface"`
	Address   string `yaml:"address"`
}

type Endpoint struct {
	Self    *bool       `yaml:"self,omitempty" json:"Self,omitempty"`
	From    *AddressRef `yaml:"from,omitempty"`
	Address string      `yaml:"address,omitempty"`
}

// endpointSourceKeys are the ways an endpoint gives its address. It writes
// exactly one; endpointSources is that rule.
var endpointSourceKeys = []string{"from", "address", "self"}

// endpointRecordLevel is walkHostMappings' level of one endpoint record:
// hosts, a host, endpoints, then the record.
const endpointRecordLevel = 7

func endpointSources(where string, written int) error {
	if written == 1 {
		return nil
	}
	return fmt.Errorf("%s needs exactly one of from, address and self", where)
}

func (e Endpoint) sources() int {
	n := 0
	for _, given := range []bool{e.From != nil, e.Address != "", e.Self != nil} {
		if given {
			n++
		}
	}
	return n
}

// Source is how e gives its address, as a reader is shown it: "self", the
// interface/address it reads, or its literal address.
func (e Endpoint) Source() string {
	switch {
	case e.Self != nil:
		return "self"
	case e.From != nil:
		return e.From.Interface + "/" + e.From.Address
	}
	return e.Address
}

// EndpointAddress resolves only local, explicitly named addresses; never DNS.
func (h Host) EndpointAddress(network string, naming Naming) (string, error) {
	e, ok := h.Endpoints[network]
	if !ok {
		return "", fmt.Errorf("endpoint %q does not exist", network)
	}
	if err := endpointSources(fmt.Sprintf("endpoint %q", network), e.sources()); err != nil {
		return "", err
	}
	if e.Self != nil {
		if !*e.Self {
			return "", fmt.Errorf("endpoint %q self must be true", network)
		}
		name, err := naming.Name(h.Alias, h.Zone)
		if err != nil {
			return "", fmt.Errorf("endpoint %q self: %w", network, err)
		}
		return name, nil
	}
	if e.From == nil {
		if !validEndpointLiteral(e.Address) {
			return "", fmt.Errorf("endpoint %q needs an unscoped IP or bare domain", network)
		}
		return e.Address, nil
	}
	a, err := h.ReferencedAddress(*e.From)
	if err != nil {
		return "", fmt.Errorf("endpoint %q: %w", network, err)
	}
	if a.Network != network {
		return "", fmt.Errorf("endpoint %q references address on network %q", network, a.Network)
	}
	if _, err := netip.ParseAddr(a.IP); err != nil {
		return "", fmt.Errorf("endpoint %q references an invalid IP", network)
	}
	return a.IP, nil
}

// ReferencedAddress resolves a reference inside this host, never another device.
func (h Host) ReferencedAddress(ref AddressRef) (InterfaceAddress, error) {
	i, ok := h.Interfaces[ref.Interface]
	if !ok {
		return InterfaceAddress{}, fmt.Errorf("interface %q does not exist", ref.Interface)
	}
	a, ok := i.Addresses[ref.Address]
	if !ok {
		return InterfaceAddress{}, fmt.Errorf("address %q on interface %q does not exist", ref.Address, ref.Interface)
	}
	return a, nil
}

// HostSource is an inventory-relative location suitable for diagnostics and edits.
func HostSource(host string) string { return HostsFilename + ": hosts." + host }

// AddressSource is where an address's IP is written, below the host or
// device at owner, a HostSource or DeviceSource.
func AddressSource(owner, iface, address string) string {
	return InterfaceSource(owner, iface) + ".addresses." + address + ".ip"
}

// InterfaceSource is where an interface is written below owner.
func InterfaceSource(owner, iface string) string { return owner + ".interfaces." + iface }

// DeviceSource is a device's location, as HostSource is a host's.
func DeviceSource(device string) string { return HostsFilename + ": devices." + device }

// resolveHosts computes each node's networks and reaches from hosts.yaml,
// and the problems it finds there, replacing any computed before. A host
// with any invalid endpoint exposes none.
func (r *Root) resolveHosts() {
	var problems []diag.Problem
	add := func(file, message string) {
		problems = append(problems, diag.Problem{File: file, Message: message, Kind: diag.Host})
	}
	bound := map[string]string{}
	for _, id := range slices.Sorted(maps.Keys(r.Hosts)) {
		h := r.Hosts[id]

		for _, network := range slices.Sorted(maps.Keys(h.Endpoints)) {
			if _, err := h.EndpointAddress(network, r.Naming); err != nil {
				add(HostsFilename, HostSource(id)+": "+err.Error())
			}
		}
	}
	for i := range r.Nodes {
		n := &r.Nodes[i]
		if n.Host == "" {
			continue
		}
		n.Networks, n.Reaches = nil, nil
		h, ok := r.Hosts[n.Host]
		if !ok {
			continue // resolve reports a host that does not exist, as every unresolved reference.
		}
		if prior, ok := bound[n.Host]; ok {
			add("", fmt.Sprintf("host %q is bound by nodes %q and %q", n.Host, prior, n.ID))
		}
		bound[n.Host] = n.ID
		networks := Networks{}
		valid := true
		for _, network := range slices.Sorted(maps.Keys(h.Endpoints)) {
			address, err := h.EndpointAddress(network, r.Naming)
			if err != nil {
				valid = false
				continue
			}
			networks[network] = address
		}
		if valid {
			n.Networks = networks
			n.Reaches = slices.Clone(h.Reaches)
		}
	}
	slices.SortFunc(problems, func(a, b diag.Problem) int { return strings.Compare(a.Message, b.Message) })
	r.Problems = slices.Concat(problems, slices.DeleteFunc(r.Problems, func(p diag.Problem) bool { return p.Kind == diag.Host }))
}

// NetworkMember is an authored address owner, never an endpoint reference.
// Owner is the key of the host or device holding the address, or the ID of
// the instance or process whose container does. A container has one address
// per network and names no Interface or AddressID.
type NetworkMember struct {
	Owner, Interface, AddressID, Network, Address, MAC, Source string
	Reservation                                                bool
}

// ID names the member in a report: its owner, and the interface and address
// that hold it when the owner has several.
func (m NetworkMember) ID() string {
	if m.Interface == "" {
		return m.Owner
	}
	return m.Owner + "/" + m.Interface + "/" + m.AddressID
}

// NetworkMembers lists each authored address once: of hosts, then of
// devices, then of containers.
func (r *Root) NetworkMembers() []NetworkMember {
	var out []NetworkMember
	for _, a := range r.Attached() {
		for _, iface := range slices.Sorted(maps.Keys(a.Interfaces)) {
			i := a.Interfaces[iface]
			for _, aid := range slices.Sorted(maps.Keys(i.Addresses)) {
				ad := i.Addresses[aid]
				out = append(out, NetworkMember{Owner: a.Key, Interface: iface, AddressID: aid, Network: ad.Network, Address: ad.IP, MAC: i.MAC,
					Reservation: ad.DHCPReservation, Source: AddressSource(a.Source, iface, aid)})
			}
		}
	}
	return append(out, r.ContainerMembers()...)
}

// ContainerMembers lists each container on a network of networks.yaml once
// per network, in node order. Its address is always a reservation: the
// container runtime assigns it without asking the network's DHCP server,
// which must therefore keep it for that container.
func (r *Root) ContainerMembers() []NetworkMember {
	var out []NetworkMember
	for _, n := range r.Nodes {
		if n.Broken != "" {
			continue
		}
		seen := map[[2]string]bool{}
		for _, inst := range n.Instances {
			owner := n.RunsAs(inst)
			for _, network := range slices.Sorted(maps.Keys(inst.Networks)) {
				if key := [2]string{owner, network}; seen[key] {
					continue
				} else {
					seen[key] = true
				}
				join := inst.Networks[network]
				out = append(out, NetworkMember{Owner: owner, Network: network, Address: join.IP, MAC: join.MAC, Reservation: true,
					Source: inst.Path + ": " + LocalName(inst.ID) + "." + YAMLKey("Program.Networks") + "." + network + ".ip"})
			}
		}
	}
	return out
}

func validEndpointLiteral(value string) bool {
	if ip, err := netip.ParseAddr(value); err == nil {
		return ip.Zone() == ""
	}
	return ValidDNSName(value)
}

// ValidDNSName accepts an ASCII DNS host name, with an optional final dot.
// CanonicalName is the form two spellings of one DNS name share: lower
// case, without a trailing dot.
func CanonicalName(name string) string { return strings.ToLower(strings.TrimSuffix(name, ".")) }

func ValidDNSName(value string) bool {
	if _, err := netip.ParseAddr(value); err == nil {
		return false
	}
	name := strings.TrimSuffix(value, ".")
	if len(name) == 0 || len(name) > 253 {
		return false
	}
	for _, label := range strings.Split(name, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

// YAML null bypasses custom unmarshalling; check nested record mappings first.
func checkHostMappings(data []byte) error {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return err
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return errors.New("hosts document must be a mapping")
	}
	return walkHostMappings(doc.Content[0], -1, map[*yaml.Node]bool{}, map[*yaml.Node]bool{})
}

func walkHostMappings(node *yaml.Node, level int, active, merging map[*yaml.Node]bool) error {
	if node.Kind == yaml.AliasNode && node.Alias != nil {
		node = node.Alias
	}
	if active[node] {
		return fmt.Errorf("cyclic host mapping at line %d", node.Line)
	}
	active[node] = true
	defer delete(active, node)
	fields, err := hostMappingEntries(node, merging)
	if err != nil {
		return err
	}
	if level == endpointRecordLevel {
		var written int
		for _, key := range endpointSourceKeys {
			if _, present := fields[key]; present {
				written++
			}
		}
		// A missing source is reported after decoding; only a key written
		// as null escapes the decoded check.
		if written > 1 {
			return endpointSources(fmt.Sprintf("endpoint at line %d", node.Line), written)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(fields)) {
		value := fields[key]
		if level == -1 {
			// A device record has a host record's shape.
			if key == "hosts" || key == "devices" {
				if err := walkHostMappings(value, 0, active, merging); err != nil {
					return err
				}
			}
			continue
		}
		if level == 0 || level == 2 || level == 4 || level == 6 {
			if err := walkHostMappings(value, level+1, active, merging); err != nil {
				return err
			}
			continue
		}
		next := -1
		if level == 1 && key == "interfaces" {
			next = 2
		}
		if level == 1 && key == "endpoints" {
			next = 6
		}
		if level == 3 && key == "addresses" {
			next = 4
		}
		if level == 7 && key == "from" {
			next = 8
		}
		if next >= 0 {
			if err := walkHostMappings(value, next, active, merging); err != nil {
				return err
			}
		}
	}
	return nil
}

// Resolve merges before checking values: explicit keys and earlier merge
// sources shadow later sources, just as the YAML decoder does.
func hostMappingEntries(node *yaml.Node, merging map[*yaml.Node]bool) (map[string]*yaml.Node, error) {
	if node.Kind == yaml.AliasNode && node.Alias != nil {
		node = node.Alias
	}
	if node.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("host records must be mappings (line %d)", node.Line)
	}
	if merging[node] {
		return nil, fmt.Errorf("cyclic host mapping at line %d", node.Line)
	}
	merging[node] = true
	defer delete(merging, node)
	out := map[string]*yaml.Node{}
	var merges []*yaml.Node
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		if key.Value == "<<" && key.Tag == "!!merge" {
			if value.Kind == yaml.AliasNode && value.Alias != nil {
				value = value.Alias
			}
			if value.Kind == yaml.SequenceNode {
				merges = append(merges, value.Content...)
			} else {
				merges = append(merges, value)
			}
		} else {
			out[key.Value] = value
		}
	}
	for _, merge := range merges {
		inherited, err := hostMappingEntries(merge, merging)
		if err != nil {
			return nil, err
		}
		for key, value := range inherited {
			if _, exists := out[key]; !exists {
				out[key] = value
			}
		}
	}
	return out, nil
}
