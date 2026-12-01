package resolve

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/d0u9/rhumb/inventory"
)

// TargetKind is what a reference names.
type TargetKind string

const (
	TargetInstance         TargetKind = "instance"
	TargetNetwork          TargetKind = "network"
	TargetRouteOrSet       TargetKind = "route or @set"
	TargetUser             TargetKind = "user"
	TargetCredential       TargetKind = "credential"
	TargetService          TargetKind = "service"
	TargetExport           TargetKind = "export"
	TargetHost             TargetKind = "host"
	TargetProcess          TargetKind = "process"
	TargetContainerNetwork TargetKind = "container network"
	TargetSelf             TargetKind = "self secret"
	TargetInterface        TargetKind = "host interface"
	TargetAddress          TargetKind = "host address"
	TargetName             TargetKind = "DNS name"
)

// Ref is one occurrence of a reference.
type Ref struct {
	// File and Path locate the value in the generator root: Path is the
	// YAML path inside File, "[i]" selecting a sequence element and
	// inventory.InstanceLocator an instance. File is empty for a value no
	// file writes, such as a derived dial or an expanded access list.
	File string
	Path []string
	// Key says the value is the last mapping key of Path, not a scalar.
	Key bool
	// Where is how a migration report names the occurrence; empty for a
	// written form whose expanded twin is reported instead.
	Where string
	Value string
	set   func(string)
}

// Change is a reference Rename rewrote.
type Change struct {
	Ref
	Old, New string
}

// ReferenceKind is one field that names another object.
type ReferenceKind struct {
	Field  inventory.Field
	Target TargetKind
	// each visits every occurrence. It is nil for a kind whose target
	// migrate does not rename; validate checks those targets itself
	// (a known violation, see AGENTS.md).
	each func(inv *inventory.Root, visit func(*Ref))
}

// Each visits every occurrence of k in inv. It visits nothing for a kind
// migrate does not rename.
func (k ReferenceKind) Each(inv *inventory.Root, visit func(Ref)) {
	if k.each != nil {
		k.each(inv, func(r *Ref) { visit(*r) })
	}
}

// Renamed reports whether Rename rewrites k.
func (k ReferenceKind) Renamed() bool { return k.each != nil }

// ReferenceKinds is every reference kind of the inventory: the only list.
func ReferenceKinds() []ReferenceKind { return slices.Clone(referenceKinds) }

var referenceKinds = []ReferenceKind{
	{"Route.Hops", TargetInstance, eachHop},
	{"Link.From", TargetInstance, eachLinkEnd("From")},
	{"Link.To", TargetInstance, eachLinkEnd("To")},
	{"Program.Dials", TargetInstance, eachDial},
	{"Unpinnable.Dials", TargetInstance, eachOverrideDial},
	{"Process.Members", TargetInstance, eachMember},
	{"Root.Universal", TargetNetwork, eachUniversal},
	{"Credential.Reaches", TargetNetwork, eachCredentialReach},
	{"Host.Reaches", TargetNetwork, eachHostReach},
	{"Host.Endpoints", TargetNetwork, eachEndpointKey},
	{"NameRef.Endpoint", TargetNetwork, eachNameEndpoint},
	{"InterfaceAddress.Network", TargetNetwork, eachAddressNetwork},
	{"Root.Sets", TargetRouteOrSet, eachSetMember},
	{"User.Access", TargetRouteOrSet, eachUserAccess},
	{"User.AccessWritten", TargetRouteOrSet, eachUserAccessWritten},
	{"Credential.Access", TargetRouteOrSet, eachCredentialAccess},
	{"Credential.AccessWritten", TargetRouteOrSet, eachCredentialAccessWritten},
	{"Profile.Access", TargetRouteOrSet, eachProfileAccess},
	{"Profile.AccessWritten", TargetRouteOrSet, eachProfileAccessWritten},
	{"Instance.Process", TargetProcess, nil},
	{"Unpinnable.Process", TargetProcess, nil},
	{"Instance.Principal", TargetUser, nil},
	{"Unpinnable.Principal", TargetUser, nil},
	{"Program.Containers", TargetContainerNetwork, nil},
	{"Unpinnable.Containers", TargetContainerNetwork, nil},
	{"Program.Service", TargetService, nil},
	{"ProcessDecl.Service", TargetService, nil},
	{"Profile.Runs", TargetService, nil},
	{"Port.Self", TargetSelf, nil},
	{"Node.Owner", TargetUser, nil},
	{"Node.Credential", TargetCredential, nil},
	{"Node.Host", TargetHost, nil},
	{"Node.Export", TargetExport, nil},
	{"Profile.Export", TargetExport, nil},
	{"User.Export", TargetExport, nil},
	{"Endpoint.From", TargetAddress, nil},
	{"AddressRef.Interface", TargetInterface, nil},
	{"AddressRef.Address", TargetAddress, nil},
	{"NameRef.Interface", TargetInterface, nil},
	{"NameRef.Address", TargetAddress, nil},
	{"Root.Names", TargetName, nil},
}

// Rename rewrites every reference to a target of kind whose name is a key
// of names to the name it maps to, in inv, and returns each change with
// where it is written. inv is a copy the caller owns; see Root.Clone.
func Rename(inv *inventory.Root, kind TargetKind, names map[string]string) []Change {
	var out []Change
	for _, k := range referenceKinds {
		if k.Target != kind || k.each == nil {
			continue
		}
		k.each(inv, func(r *Ref) {
			name, rest := subject(kind, r.Value)
			to, ok := names[name]
			if !ok || name == "" {
				return
			}
			next := to + rest
			r.set(next)
			out = append(out, Change{Ref: *r, Old: r.Value, New: next})
		})
	}
	return out
}

// subject splits a value into the name it refers to and what follows it.
func subject(kind TargetKind, value string) (string, string) {
	switch kind {
	case TargetInstance:
		if name, port, ok := strings.Cut(value, ":"); ok {
			return name, ":" + port
		}
	case TargetRouteOrSet:
		if strings.HasPrefix(value, inventory.SetPrefix) {
			return "", ""
		}
	}
	return value, ""
}

func index(i int) string { return "[" + strconv.Itoa(i) + "]" }

func path(parts ...string) []string { return parts }

// eachIn visits list's elements, each written at base+[i].
func eachIn(list []string, file string, base []string, where string, visit func(*Ref)) {
	for i := range list {
		r := &Ref{Value: list[i], Where: where, set: func(v string) { list[i] = v }}
		if file != "" {
			r.File, r.Path = file, append(slices.Clone(base), index(i))
		}
		visit(r)
	}
}

func eachHop(inv *inventory.Root, visit func(*Ref)) {
	for _, name := range slices.Sorted(maps.Keys(inv.Routes)) {
		scope, local := inventory.RouteScope(name)
		base := path(inventory.YAMLKey("routesFile.Routes"))
		if scope != "" {
			base = append(base, scope)
		}
		base = append(base, local, inventory.YAMLKey("Route.Hops"))
		eachIn(inv.Routes[name].Hops, inventory.RoutesFilename, base, inventory.RoutesFilename+": "+name+".hops", visit)
	}
}

func eachLinkEnd(end string) func(*inventory.Root, func(*Ref)) {
	return func(inv *inventory.Root, visit func(*Ref)) {
		for _, name := range slices.Sorted(maps.Keys(inv.Links)) {
			key := inventory.YAMLKey(inventory.Field("Link." + end))
			visit(&Ref{
				File: inventory.LinksFilename, Path: path(inventory.YAMLKey("linksFile.Links"), name, key),
				Where: inventory.LinksFilename + ": " + name + "." + key, Value: linkEnd(inv.Links[name], end),
				set: func(v string) {
					l := inv.Links[name]
					if end == "From" {
						l.From = v
					} else {
						l.To = v
					}
					inv.Links[name] = l
				},
			})
		}
	}
}

func linkEnd(l inventory.Link, end string) string {
	if end == "From" {
		return l.From
	}
	return l.To
}

func eachDialMap(dials map[string]string, derived map[string]bool, file string, base []string, where string, visit func(*Ref)) {
	for _, name := range slices.Sorted(maps.Keys(dials)) {
		r := &Ref{Value: dials[name], Where: where + name, set: func(v string) { dials[name] = v }}
		if file != "" && !derived[name] {
			r.File, r.Path = file, append(slices.Clone(base), inventory.YAMLKey("Program.Dials"), name)
		}
		visit(r)
	}
}

func eachDial(inv *inventory.Root, visit func(*Ref)) {
	for i := range inv.Nodes {
		n := &inv.Nodes[i]
		for j := range n.Instances {
			p := &n.Instances[j].Program
			name := inventory.LocalName(p.ID)
			eachDialMap(p.Dials, p.DialsDerived, p.Path, inventory.InstancePath(n.Path, p.Path, name),
				p.Path+": "+name+".dials.", visit)
		}
		for j := range n.Processes {
			p := &n.Processes[j].Program
			eachDialMap(p.Dials, p.DialsDerived, "", nil, p.Path+": "+inventory.LocalName(p.ID)+".dials.", visit)
		}
	}
}

func eachOverrideDial(inv *inventory.Root, visit func(*Ref)) {
	for i := range inv.Nodes {
		n := &inv.Nodes[i]
		for j := range n.Overrides {
			o := &n.Overrides[j]
			name := inventory.LocalName(o.ID)
			eachDialMap(o.Unpinnable.Dials, nil, o.Path, inventory.InstancePath(n.Path, o.Path, name),
				o.Path+": "+name+".dials.", visit)
		}
	}
}

func eachMember(inv *inventory.Root, visit func(*Ref)) {
	for i := range inv.Nodes {
		for j := range inv.Nodes[i].Processes {
			eachIn(inv.Nodes[i].Processes[j].Members, "", nil, "", visit)
		}
	}
}

func eachUniversal(inv *inventory.Root, visit func(*Ref)) {
	if inv.Universal == "" {
		return
	}
	key := inventory.YAMLKey("networksFile.Universal")
	visit(&Ref{File: inventory.NetworksFilename, Path: path(key), Where: inventory.NetworksFilename + ": " + key,
		Value: inv.Universal, set: func(v string) { inv.Universal = v }})
}

func eachUser(inv *inventory.Root, credential func(user, name string, c inventory.Credential, base []string), user func(name string, u inventory.User, base []string)) {
	for _, u := range slices.Sorted(maps.Keys(inv.Users)) {
		base := path(inventory.YAMLKey("usersFile.Users"), u)
		if user != nil {
			user(u, inv.Users[u], base)
		}
		for _, c := range slices.Sorted(maps.Keys(inv.Users[u].Credentials)) {
			if credential != nil {
				credential(u, c, inv.Users[u].Credentials[c], append(slices.Clone(base), inventory.YAMLKey("User.Credentials"), c))
			}
		}
	}
}

func usersWhere(parts ...string) string {
	return inventory.UsersFilename + ": " + strings.Join(parts, ".")
}

func eachCredentialReach(inv *inventory.Root, visit func(*Ref)) {
	eachUser(inv, func(u, name string, c inventory.Credential, base []string) {
		key := inventory.YAMLKey("Credential.Reaches")
		eachIn(c.Reaches, inventory.UsersFilename, append(base, key),
			usersWhere("users", u, "credentials", name, key), visit)
	}, nil)
}

func eachUserAccess(inv *inventory.Root, visit func(*Ref)) {
	eachUser(inv, nil, func(name string, u inventory.User, _ []string) {
		eachIn(u.Access, "", nil, usersWhere("users", name, "access"), visit)
	})
}

func eachUserAccessWritten(inv *inventory.Root, visit func(*Ref)) {
	eachUser(inv, nil, func(name string, u inventory.User, base []string) {
		eachIn(u.AccessWritten, inventory.UsersFilename, append(base, inventory.YAMLKey("User.Access")), "", visit)
	})
}

func eachCredentialAccess(inv *inventory.Root, visit func(*Ref)) {
	eachUser(inv, func(u, name string, c inventory.Credential, _ []string) {
		eachIn(c.Access, "", nil, usersWhere("users", u, "credentials", name, "access"), visit)
	}, nil)
}

func eachCredentialAccessWritten(inv *inventory.Root, visit func(*Ref)) {
	eachUser(inv, func(_, _ string, c inventory.Credential, base []string) {
		eachIn(c.AccessWritten, inventory.UsersFilename, append(base, inventory.YAMLKey("Credential.Access")), "", visit)
	}, nil)
}

func eachSetMember(inv *inventory.Root, visit func(*Ref)) {
	key := inventory.YAMLKey("usersFile.Sets")
	for _, name := range slices.Sorted(maps.Keys(inv.Sets)) {
		eachIn(inv.Sets[name], inventory.UsersFilename, path(key, name), usersWhere(key, name), visit)
	}
}

func eachProfile(inv *inventory.Root, visit func(n *inventory.Node, name string, p inventory.Profile)) {
	for i := range inv.Nodes {
		n := &inv.Nodes[i]
		for _, name := range slices.Sorted(maps.Keys(n.Profiles)) {
			visit(n, name, n.Profiles[name])
		}
	}
}

func eachProfileAccess(inv *inventory.Root, visit func(*Ref)) {
	eachProfile(inv, func(n *inventory.Node, name string, p inventory.Profile) {
		eachIn(p.Access, "", nil, n.Path+": profiles."+name+".access", visit)
	})
}

func eachProfileAccessWritten(inv *inventory.Root, visit func(*Ref)) {
	eachProfile(inv, func(n *inventory.Node, name string, p inventory.Profile) {
		eachIn(p.AccessWritten, n.Path, path(inventory.YAMLKey("Node.Profiles"), name, inventory.YAMLKey("Profile.Access")), "", visit)
	})
}

func eachHost(inv *inventory.Root, visit func(key string, h inventory.Host, base []string)) {
	for _, key := range slices.Sorted(maps.Keys(inv.Hosts)) {
		visit(key, inv.Hosts[key], path(inventory.YAMLKey("hostsFile.Hosts"), key))
	}
}

func eachHostReach(inv *inventory.Root, visit func(*Ref)) {
	eachHost(inv, func(key string, h inventory.Host, base []string) {
		eachIn(h.Reaches, inventory.HostsFilename, append(base, inventory.YAMLKey("Host.Reaches")),
			inventory.HostSource(key)+".reaches", visit)
	})
}

func eachEndpointKey(inv *inventory.Root, visit func(*Ref)) {
	eachHost(inv, func(key string, h inventory.Host, base []string) {
		for _, network := range slices.Sorted(maps.Keys(h.Endpoints)) {
			visit(&Ref{
				File: inventory.HostsFilename, Path: append(base, inventory.YAMLKey("Host.Endpoints"), network), Key: true,
				Where: inventory.HostSource(key) + ".endpoints." + network, Value: network,
				set: func(v string) {
					e := h.Endpoints[network]
					delete(h.Endpoints, network)
					h.Endpoints[v] = e
				},
			})
		}
	})
}

func eachNameEndpoint(inv *inventory.Root, visit func(*Ref)) {
	eachHost(inv, func(key string, h inventory.Host, base []string) {
		for _, name := range slices.Sorted(maps.Keys(h.Names)) {
			refs := h.Names[name]
			for i := range refs {
				if refs[i].Endpoint == "" {
					continue
				}
				visit(&Ref{
					File: inventory.HostsFilename, Path: append(slices.Clone(base), inventory.YAMLKey("Host.Names"), name, index(i), inventory.YAMLKey("NameRef.Endpoint")),
					Where: inventory.HostSource(key) + ".names." + name, Value: refs[i].Endpoint,
					set: func(v string) { refs[i].Endpoint = v },
				})
			}
		}
	})
}

func eachAddressNetwork(inv *inventory.Root, visit func(*Ref)) {
	eachHost(inv, func(key string, h inventory.Host, base []string) {
		for _, iface := range slices.Sorted(maps.Keys(h.Interfaces)) {
			addresses := h.Interfaces[iface].Addresses
			for _, id := range slices.Sorted(maps.Keys(addresses)) {
				visit(&Ref{
					File: inventory.HostsFilename,
					Path: append(slices.Clone(base), inventory.YAMLKey("Host.Interfaces"), iface,
						inventory.YAMLKey("Interface.Addresses"), id, inventory.YAMLKey("InterfaceAddress.Network")),
					Where: inventory.AddressSource(key, iface, id), Value: addresses[id].Network,
					set: func(v string) {
						a := addresses[id]
						a.Network = v
						addresses[id] = a
					},
				})
			}
		}
	})
}
