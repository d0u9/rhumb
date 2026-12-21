package resolve

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/d0u9/rhumb/diag"
	"github.com/d0u9/rhumb/inventory"
)

// TargetKind is what a reference names.
type TargetKind string

const (
	TargetRouteName        TargetKind = "route entrance name"
	TargetRouteScope       TargetKind = "route scope"
	TargetInstance         TargetKind = "instance"
	TargetNetwork          TargetKind = "network"
	TargetRoute            TargetKind = "route"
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
	TargetZone             TargetKind = "naming zone"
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
	// Defaulted says inventory.Load supplied the value and no file holds it,
	// so a migration has nothing to rewrite there.
	Defaulted bool
	// Where is how a migration report names the occurrence; empty for a
	// written form whose expanded twin is reported instead.
	Where string
	Value string
	// Owner is the object that holds the reference, as a diagnostic names
	// it: `instance "node-a/app"`, `user "alice"`.
	Owner string
	// Scope is the namespace a local Value is unique in: the node a process
	// or container network belongs to, the user a credential belongs to,
	// the host an interface belongs to. Empty for a value unique on its own.
	Scope string
	set   func(string)
	// ownerID is the object holding the reference; key names the entry of
	// that owner it sits in: a dial's name, a container network's name.
	ownerID, key string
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
	// each visits every occurrence.
	each func(inv *inventory.Root, visit func(*Ref))
	// rename says Rename rewrites the kind: migrate renames its target.
	rename bool
}

// Each visits every occurrence of k in inv.
func (k ReferenceKind) Each(inv *inventory.Root, visit func(Ref)) {
	k.each(inv, func(r *Ref) { visit(*r) })
}

// Renamed reports whether Rename rewrites k.
func (k ReferenceKind) Renamed() bool { return k.rename }

// ReferenceKinds is every reference kind of the inventory: the only list.
func ReferenceKinds() []ReferenceKind { return slices.Clone(referenceKinds) }

var referenceKinds = []ReferenceKind{
	{"Instance.BackendFor", TargetInstance, eachInstanceField("Instance.BackendFor", func(i *inventory.Instance) *string { return &i.BackendFor }, nil), true},
	{"Instance.ActiveIngress", TargetInstance, eachInstanceField("Instance.ActiveIngress", func(i *inventory.Instance) *string { return &i.ActiveIngress }, nil), true},
	{"Instance.IngressSource", TargetInstance, eachInstanceField("Instance.IngressSource", func(i *inventory.Instance) *string { return &i.IngressSource }, nil), true},
	{"Route.Hops", TargetInstance, eachHop, true},
	{"Route.Scope", TargetRouteScope, eachRouteScope, false},
	{"Route.Also", TargetRouteScope, eachRouteAlso, true},
	{"Route.Name", TargetRouteName, eachRouteName, true},
	{"Link.From", TargetInstance, eachLinkEnd("From"), true},
	{"Link.To", TargetInstance, eachLinkEnd("To"), true},
	{"Program.Dials", TargetInstance, eachDial, true},
	{"Node.ProcessDecls", TargetProcess, eachProcessDecl, true},
	{"Root.Universal", TargetNetwork, eachUniversal, true},
	{"Credential.Reaches", TargetNetwork, eachCredentialReach, true},
	{"Host.Reaches", TargetNetwork, eachHostReach, true},
	{"Host.Endpoints", TargetNetwork, eachEndpointKey, true},
	{"InterfaceAddress.Network", TargetNetwork, eachAddressNetwork, true},
	{"Program.Networks", TargetNetwork, eachProgramNetworks, true},
	{"Node.Uplinks", TargetNetwork, eachUplink, true},
	{"Root.Sets", TargetRoute, eachSetMember, true},
	{"User.Access", TargetRoute, eachUserAccess, true},
	{"User.AccessWritten", TargetRouteOrSet, eachUserAccessWritten, true},
	{"Credential.Access", TargetRoute, eachCredentialAccess, true},
	{"Credential.AccessWritten", TargetRouteOrSet, eachCredentialAccessWritten, true},
	{"Profile.Access", TargetRoute, eachProfileAccess, true},
	{"Profile.AccessWritten", TargetRouteOrSet, eachProfileAccessWritten, true},
	{"Instance.Process", TargetProcess, eachInstanceProcess, true},
	{"Instance.Principal", TargetUser, eachInstancePrincipal, false},
	{"Program.Containers", TargetContainerNetwork, eachProgramContainers, true},
	{"ContainerNetwork.Router", TargetInstance, eachContainerRouter, true},
	{"Program.Service", TargetService, eachProgramService, false},
	{"ProcessDecl.Service", TargetService, eachProcessDeclService, false},
	{"Profile.Runs", TargetService, eachProfileRuns, false},
	{"Port.Self", TargetSelf, eachPortSelf, false},
	{"ArtifactExport.User", TargetUser, artifactField("ArtifactExport.User", func(e *inventory.ArtifactExport) *string { return &e.User }), true},
	{"ArtifactExport.Export", TargetExport, artifactField("ArtifactExport.Export", func(e *inventory.ArtifactExport) *string { return &e.Export }), true},
	{"Node.Owner", TargetUser, eachNodeOwner, false},
	{"Node.Credential", TargetCredential, eachNodeCredential, false},
	{"Node.Host", TargetHost, eachNodeHost, false},
	{"Node.Export", TargetExport, eachNodeExport, false},
	{"Profile.Export", TargetExport, eachProfileExport, false},
	{"User.Export", TargetExport, eachUserExport, false},
	{"AddressRef.Interface", TargetInterface, eachAddressRefInterface, false},
	{"AddressRef.Address", TargetAddress, eachAddressRefAddress, false},
	{"Attachment.Primary", TargetInterface, eachPrimary, false},
	{"Host.Zone", TargetZone, eachHostZone, true},
	{"Naming.DeviceZone", TargetZone, eachDeviceZone, true},
	{"Naming.ContainerZone", TargetZone, eachContainerZone, true},
	{"ValueUpstream.Instance", TargetInstance, eachValueUpstream, true},
	{"Root.Names", TargetName, eachRootNames, false},
}

// covers lists, for a target kind whose names include another kind's, the
// kinds a rename of it also rewrites: renaming a route renames it where a
// route alone is named as well as where a route or a set may be.
var covers = map[TargetKind][]TargetKind{TargetRouteOrSet: {TargetRoute}, TargetNetwork: {TargetRouteScope}}

// targetCovers is kind and every kind a rename of it also rewrites.
func targetCovers(kind TargetKind) []TargetKind { return append([]TargetKind{kind}, covers[kind]...) }

// Rename rewrites every reference to a target of kind whose name is a key
// of names to the name it maps to, in inv, and returns each change with
// where it is written. inv is a copy the caller owns; see Root.Clone.
func Rename(inv *inventory.Root, kind TargetKind, names map[string]string) []Change {
	var out []Change
	for _, k := range referenceKinds {
		if !slices.Contains(targetCovers(kind), k.Target) || !k.rename {
			continue
		}
		k.each(inv, func(r *Ref) {
			name, rest := subject(kind, r.Value)
			key := name
			if r.Scope != "" {
				// A scoped value is local: its key names the scope too, and
				// what is written back is the new local name.
				key = inventory.QualifiedID(r.Scope, name)
			}
			to, ok := names[key]
			if !ok || name == "" {
				return
			}
			if r.Scope != "" {
				to = inventory.LocalName(to)
			}
			next := to + rest
			if next == r.Value {
				return
			}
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

// eachKey visits m's keys in order, each written at base+key.
func eachKey[V any](m map[string]V, file string, base []string, where string, visit func(*Ref)) {
	for _, name := range slices.Sorted(maps.Keys(m)) {
		visit(&Ref{File: file, Path: append(slices.Clone(base), name), Key: true, Where: where + "." + name, Value: name,
			set: func(next string) {
				value := m[name]
				delete(m, name)
				m[next] = value
			}})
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
		eachIn(inv.Routes[name].Hops, inventory.RoutesFilename, base, inventory.RoutesFilename+": "+name+".hops", func(r *Ref) {
			r.ownerID = name
			visit(r)
		})
	}
}

func eachLinkEnd(end string) func(*inventory.Root, func(*Ref)) {
	return func(inv *inventory.Root, visit func(*Ref)) {
		for _, name := range slices.Sorted(maps.Keys(inv.Links)) {
			key := inventory.YAMLKey(inventory.Field("Link." + end))
			visit(&Ref{
				File: inventory.LinksFilename, Path: path(inventory.YAMLKey("linksFile.Links"), name, key), ownerID: name,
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

func eachDialMap(dials map[string]string, file string, base []string, where string, visit func(*Ref)) {
	for _, name := range slices.Sorted(maps.Keys(dials)) {
		r := &Ref{Value: dials[name], Where: where + name, key: name, set: func(v string) { dials[name] = v }}
		if file != "" {
			r.File, r.Path = file, append(slices.Clone(base), inventory.YAMLKey("Program.Dials"), name)
		}
		visit(r)
	}
}

func eachDial(inv *inventory.Root, visit func(*Ref)) {
	for i := range inv.Nodes {
		n := &inv.Nodes[i]
		if n.Broken != "" {
			continue
		}
		for j := range n.Instances {
			p := &n.Instances[j].Program
			name := inventory.LocalName(p.ID)
			eachDialMap(p.Dials, p.Path, inventory.InstancePath(n.Path, p.Path, name),
				p.Path+": "+name+".dials.", func(r *Ref) {
					r.ownerID = p.ID
					visit(r)
				})
		}
	}
}

// eachProcessDecl visits each declared process's name, the key it is
// written under in its node's `processes`. Renaming it renames the process.
func eachProcessDecl(inv *inventory.Root, visit func(*Ref)) {
	key := inventory.YAMLKey("Node.ProcessDecls")
	for i := range inv.Nodes {
		n := &inv.Nodes[i]
		for _, name := range slices.Sorted(maps.Keys(n.ProcessDecls)) {
			visit(&Ref{
				File: n.Path, Path: path(key, name), Key: true, Scope: n.ID,
				Where: n.Path + ": " + key + "." + name, Value: name,
				set: func(v string) {
					decl := n.ProcessDecls[name]
					delete(n.ProcessDecls, name)
					n.ProcessDecls[v] = decl
				},
			})
		}
	}
}

// eachInstanceProcess visits each instance's `process`, the name of a
// process declared on the same node.
func eachInstanceProcess(inv *inventory.Root, visit func(*Ref)) {
	key := inventory.YAMLKey("Instance.Process")
	for i := range inv.Nodes {
		n := &inv.Nodes[i]
		for j := range n.Instances {
			inst := &n.Instances[j]
			if inst.Process == "" {
				continue
			}
			name := inventory.LocalName(inst.ID)
			visit(&Ref{
				File: inst.Path, Path: append(inventory.InstancePath(n.Path, inst.Path, name), key), Scope: n.ID, Owner: instanceOwner(inst.ID),
				Where: inst.Path + ": " + name + "." + key, Value: inst.Process,
				set: func(v string) { inst.Process = v },
			})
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
			usersWhere("users", u, "credentials", name, key), owned("user "+strconv.Quote(u)+": credential "+strconv.Quote(name), "", visit))
	}, nil)
}

func eachUserAccess(inv *inventory.Root, visit func(*Ref)) {
	eachUser(inv, nil, func(name string, u inventory.User, _ []string) {
		eachIn(u.Access, "", nil, usersWhere("users", name, "access"), owned("user "+strconv.Quote(name), "", visit))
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
		eachIn(inv.Sets[name], inventory.UsersFilename, path(key, name), usersWhere(key, name), owned("set "+strconv.Quote(name), "", visit))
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

func eachAddressNetwork(inv *inventory.Root, visit func(*Ref)) {
	for _, a := range inv.Attached() {
		base := append(slices.Clone(a.Path), inventory.YAMLKey("Attachment.Interfaces"))
		for _, iface := range slices.Sorted(maps.Keys(a.Interfaces)) {
			addresses := a.Interfaces[iface].Addresses
			for _, id := range slices.Sorted(maps.Keys(addresses)) {
				visit(&Ref{
					File:  inventory.HostsFilename,
					Path:  append(slices.Clone(base), iface, inventory.YAMLKey("Interface.Addresses"), id, inventory.YAMLKey("InterfaceAddress.Network")),
					Where: inventory.AddressSource(a.Source, iface, id), Value: addresses[id].Network,
					set: func(v string) {
						a := addresses[id]
						a.Network = v
						addresses[id] = a
					},
				})
			}
		}
	}
}

// eachPrimary visits the interface each named host and device answers on.
func eachPrimary(inv *inventory.Root, visit func(*Ref)) {
	for _, a := range inv.Attached() {
		if a.Primary != "" {
			visit(&Ref{Where: a.Source + ".primary", Value: a.Primary, Owner: a.Source, Scope: a.Key})
		}
	}
}

func eachHostZone(inv *inventory.Root, visit func(*Ref)) {
	eachHost(inv, func(key string, h inventory.Host, base []string) {
		if h.Zone == "" {
			return
		}
		source := inventory.HostSource(key)
		ref := scalar(inventory.HostsFilename, append(base, "zone"), source+".zone", source, "", &h.Zone)
		ref.set = func(value string) { h.Zone = value; inv.Hosts[key] = h }
		visit(ref)
	})
}

func eachDeviceZone(inv *inventory.Root, visit func(*Ref)) {
	if inv.Naming.DeviceZone != "" {
		visit(scalar(inventory.NamingFilename, path("device_zone"), inventory.NamingFilename+": device_zone", inventory.NamingFilename, "", &inv.Naming.DeviceZone))
	}
}

func eachContainerZone(inv *inventory.Root, visit func(*Ref)) {
	if inv.Naming.ContainerZone != "" {
		key := inventory.YAMLKey("Naming.ContainerZone")
		visit(scalar(inventory.NamingFilename, path(key), inventory.NamingFilename+": "+key, inventory.NamingFilename, "", &inv.Naming.ContainerZone))
	}
}

func eachValueUpstream(inv *inventory.Root, visit func(*Ref)) {
	add := func(p *inventory.ValueUpstream, id, file string, at []string, where string) {
		if p == nil {
			return
		}
		at = append(slices.Clone(at), "upstream", "instance")
		ref := scalar(file, at, where+"upstream.instance", instanceOwner(id), "", &p.Instance)
		ref.ownerID = id
		visit(ref)
	}
	eachInstance(inv, func(_ *inventory.Node, inst *inventory.Instance, at []string, where, _ string) {
		add(inst.Upstream, inst.ID, inst.Path, at, where)
	})
	field := inventory.YAMLKey("Node.ProcessDecls")
	for _, n := range inv.Nodes {
		for _, name := range slices.Sorted(maps.Keys(n.ProcessDecls)) {
			add(n.ProcessDecls[name].Upstream, inventory.QualifiedID(n.ID, name), n.Path,
				path(field, name), n.Path+": "+field+"."+name+".")
		}
	}
}

// scalar is a Ref to one string field, written at path in file.
func scalar(file string, at []string, where, owner, scope string, value *string) *Ref {
	r := &Ref{Where: where, Value: *value, Owner: owner, Scope: scope, set: func(v string) { *value = v }}
	if file != "" {
		r.File, r.Path = file, at
	}
	return r
}

func instanceOwner(id string) string { return "instance " + strconv.Quote(id) }

func nodeOwner(id string) string { return "node " + strconv.Quote(id) }

// eachInstance visits each authored instance with where its fields are
// written and the diagnostic naming it.
func eachInstance(inv *inventory.Root, visit func(n *inventory.Node, inst *inventory.Instance, at []string, where, owner string)) {
	for i := range inv.Nodes {
		n := &inv.Nodes[i]
		for j := range n.Instances {
			inst := &n.Instances[j]
			name := inventory.LocalName(inst.ID)
			visit(n, inst, inventory.InstancePath(n.Path, inst.Path, name), inst.Path+": "+name+".", instanceOwner(inst.ID))
		}
	}
}

func eachInstanceField(field inventory.Field, value func(*inventory.Instance) *string, scope func(*inventory.Node) string) func(*inventory.Root, func(*Ref)) {
	return func(inv *inventory.Root, visit func(*Ref)) {
		key := inventory.YAMLKey(field)
		eachInstance(inv, func(n *inventory.Node, inst *inventory.Instance, at []string, where, owner string) {
			if v := value(inst); *v != "" {
				s := ""
				if scope != nil {
					s = scope(n)
				}
				r := scalar(inst.Path, append(slices.Clone(at), key), where+key, owner, s, v)
				r.ownerID = inst.ID
				visit(r)
			}
		})
	}
}

var eachInstancePrincipal = eachInstanceField("Instance.Principal", func(i *inventory.Instance) *string { return &i.Principal }, nil)

var eachProgramService = eachInstanceField("Program.Service", func(i *inventory.Instance) *string { return &i.Service }, nil)

// eachProgramContainers visits each container network an instance joins,
// a name its node declares.
func eachProgramContainers(inv *inventory.Root, visit func(*Ref)) {
	key := inventory.YAMLKey("Program.Containers")
	eachInstance(inv, func(n *inventory.Node, inst *inventory.Instance, at []string, where, owner string) {
		for _, name := range slices.Sorted(maps.Keys(inst.Containers)) {
			visit(&Ref{File: inst.Path, Path: append(slices.Clone(at), key, name), Key: true, Defaulted: inst.ContainersDefaulted,
				Where: where + key + "." + name, Value: name, Owner: owner, Scope: n.ID,
				set: func(next string) {
					address := inst.Containers[name]
					delete(inst.Containers, name)
					inst.Containers[next] = address
				}})
		}
	})
}

// eachProgramNetworks visits each network an instance's container is a
// member of.
func eachProgramNetworks(inv *inventory.Root, visit func(*Ref)) {
	key := inventory.YAMLKey("Program.Networks")
	eachInstance(inv, func(_ *inventory.Node, inst *inventory.Instance, at []string, where, owner string) {
		eachKey(inst.Networks, inst.Path, append(slices.Clone(at), key), where+key, owned(owner, "", visit))
	})
}

// eachUplink visits each network a node's containers get on.
func eachUplink(inv *inventory.Root, visit func(*Ref)) {
	key := inventory.YAMLKey("Node.Uplinks")
	for i := range inv.Nodes {
		n := &inv.Nodes[i]
		eachKey(n.Uplinks, n.Path, path(key), n.Path+": "+key, owned(nodeOwner(n.ID), "", visit))
	}
}

// eachPortSelf visits each own secret a port hands out.
func eachPortSelf(inv *inventory.Root, visit func(*Ref)) {
	key := inventory.YAMLKey("Program.Ports")
	eachInstance(inv, func(n *inventory.Node, inst *inventory.Instance, at []string, where, owner string) {
		for _, port := range slices.Sorted(maps.Keys(inst.Ports)) {
			eachIn(inst.Ports[port].Self, "", nil, where+key+"."+port+".self", func(r *Ref) {
				r.Owner, r.Scope = owner, inst.ID
				visit(r)
			})
		}
	})
}

// eachNodeField visits one string field of each node file.
func eachNodeField(field inventory.Field, value func(*inventory.Node) *string, scope func(*inventory.Node) string) func(*inventory.Root, func(*Ref)) {
	return func(inv *inventory.Root, visit func(*Ref)) {
		key := inventory.YAMLKey(field)
		for i := range inv.Nodes {
			n := &inv.Nodes[i]
			if v := value(n); *v != "" {
				s := ""
				if scope != nil {
					s = scope(n)
				}
				visit(scalar(n.Path, path(key), n.Path+": "+key, nodeOwner(n.ID), s, v))
			}
		}
	}
}

func artifactField(field inventory.Field, value func(*inventory.ArtifactExport) *string) func(*inventory.Root, func(*Ref)) {
	return func(inv *inventory.Root, visit func(*Ref)) {
		for _, n := range inv.Nodes {
			for _, name := range slices.Sorted(maps.Keys(n.Artifacts)) {
				exports := n.Artifacts[name].Exports
				for _, out := range slices.Sorted(maps.Keys(exports)) {
					e := exports[out]
					at := path(inventory.YAMLKey("Node.Artifacts"), name, inventory.YAMLKey("Artifact.Exports"), out, inventory.YAMLKey(field))
					ref := scalar(n.Path, at, n.Path+": "+strings.Join(at, "."), nodeOwner(n.ID), "", value(&e))
					ref.set = func(next string) { entry := exports[out]; *value(&entry) = next; exports[out] = entry }
					visit(ref)
				}
			}
		}
	}
}

var eachNodeOwner = eachNodeField("Node.Owner", func(n *inventory.Node) *string { return &n.Owner }, nil)

// A device's credential is one of its owner's.
var eachNodeCredential = eachNodeField("Node.Credential", func(n *inventory.Node) *string { return &n.Credential }, func(n *inventory.Node) string { return n.Owner })

var eachNodeHost = eachNodeField("Node.Host", func(n *inventory.Node) *string { return &n.Host }, nil)

var eachNodeExport = eachNodeField("Node.Export", func(n *inventory.Node) *string { return &n.Export }, nil)

// eachProcessDeclService visits the service each declared process runs.
func eachProcessDeclService(inv *inventory.Root, visit func(*Ref)) {
	key, field := inventory.YAMLKey("Node.ProcessDecls"), inventory.YAMLKey("ProcessDecl.Service")
	for i := range inv.Nodes {
		n := &inv.Nodes[i]
		for _, name := range slices.Sorted(maps.Keys(n.ProcessDecls)) {
			// A process runs as a program, and is named as an instance is.
			if service := n.ProcessDecls[name].Service; service != "" {
				visit(&Ref{File: n.Path, Path: path(key, name, field), Where: n.Path + ": " + key + "." + name + "." + field,
					Value: service, Owner: instanceOwner(inventory.QualifiedID(n.ID, name))})
			}
		}
	}
}

// eachProfileField visits one string field of each device profile.
func eachProfileField(field inventory.Field, value func(inventory.Profile) string) func(*inventory.Root, func(*Ref)) {
	return func(inv *inventory.Root, visit func(*Ref)) {
		key := inventory.YAMLKey(field)
		eachProfile(inv, func(n *inventory.Node, name string, p inventory.Profile) {
			if v := value(p); v != "" {
				visit(&Ref{File: n.Path, Path: path(inventory.YAMLKey("Node.Profiles"), name, key),
					Where: n.Path + ": profiles." + name + "." + key, Value: v,
					Owner: nodeOwner(n.ID) + ": profile " + strconv.Quote(name)})
			}
		})
	}
}

var eachProfileRuns = eachProfileField("Profile.Runs", func(p inventory.Profile) string { return p.Runs })

var eachProfileExport = eachProfileField("Profile.Export", func(p inventory.Profile) string { return p.Export })

// eachUserExport visits the export each person's own files narrow to.
func eachUserExport(inv *inventory.Root, visit func(*Ref)) {
	key := inventory.YAMLKey("User.Export")
	eachUser(inv, nil, func(name string, u inventory.User, base []string) {
		if u.Export != "" {
			visit(&Ref{File: inventory.UsersFilename, Path: append(base, key), Where: usersWhere("users", name, key),
				Value: u.Export, Owner: "user " + strconv.Quote(name)})
		}
	})
}

// eachEndpointRef visits the address an endpoint takes from one of its
// host's interfaces, as value reads it.
func eachEndpointRef(value func(inventory.AddressRef) string) func(*inventory.Root, func(*Ref)) {
	return func(inv *inventory.Root, visit func(*Ref)) {
		eachHost(inv, func(key string, h inventory.Host, base []string) {
			for _, network := range slices.Sorted(maps.Keys(h.Endpoints)) {
				if from := h.Endpoints[network].From; from != nil {
					visit(&Ref{Where: inventory.HostSource(key) + ".endpoints." + network + ".from",
						Value: value(*from), Owner: inventory.HostSource(key), Scope: key})
				}
			}
		})
	}
}

var eachAddressRefInterface = eachEndpointRef(func(a inventory.AddressRef) string { return a.Interface })

var eachAddressRefAddress = eachEndpointRef(func(a inventory.AddressRef) string { return a.Interface + "." + a.Address })

// eachRootNames visits each names.yaml alias's target.
func eachRootNames(inv *inventory.Root, visit func(*Ref)) {
	for _, alias := range slices.Sorted(maps.Keys(inv.Names)) {
		visit(&Ref{Where: inventory.NamesFilename + ": " + alias, Value: inv.Names[alias], Owner: inventory.NamesFilename + ": " + strconv.Quote(alias)})
	}
}

// owned visits each Ref as held by owner, in scope.
func owned(owner, scope string, visit func(*Ref)) func(*Ref) {
	return func(r *Ref) {
		r.Owner, r.Scope = owner, scope
		visit(r)
	}
}

// References reads occurrences through the registered declaration.
func References(inv *inventory.Root, field inventory.Field, visit func(Ref)) {
	for _, kind := range referenceKinds {
		if kind.Field == field {
			kind.Each(inv, visit)
			return
		}
	}
}

func eachRouteScope(inv *inventory.Root, visit func(*Ref)) {
	for _, name := range slices.Sorted(maps.Keys(inv.Routes)) {
		if scope := inv.Routes[name].Scope; scope != "" {
			visit(&Ref{ownerID: name, Value: scope, File: inventory.RoutesFilename,
				Path: path(inventory.YAMLKey("routesFile.Routes"), scope), Key: true, Owner: name})
		}
	}
}

func routePath(name string) []string {
	scope, local := inventory.RouteScope(name)
	root := inventory.YAMLKey("routesFile.Routes")
	if scope != "" {
		return path(root, scope, local)
	}
	return path(root, local)
}

func eachRouteAlso(inv *inventory.Root, visit func(*Ref)) {
	key := inventory.YAMLKey("Route.Also")
	for _, name := range slices.Sorted(maps.Keys(inv.Routes)) {
		eachIn(inv.Routes[name].Also, inventory.RoutesFilename, append(routePath(name), key), "route "+name+"."+key, func(r *Ref) {
			r.Owner, r.ownerID = name, name
			visit(r)
		})
	}
}

func eachRouteName(inv *inventory.Root, visit func(*Ref)) {
	key := inventory.YAMLKey("Route.Name")
	for _, name := range slices.Sorted(maps.Keys(inv.Routes)) {
		route := inv.Routes[name]
		if route.Name == "" {
			continue
		}
		r := scalar(inventory.RoutesFilename, append(routePath(name), key), "route "+name+"."+key, name, name, &route.Name)
		r.set = func(value string) {
			r := inv.Routes[name]
			r.Name = value
			inv.Routes[name] = r
		}
		visit(r)
	}
}

// RoutesInScope enumerates the route keys with a reference to scope.
func RoutesInScope(inv *inventory.Root, scope string) []string {
	var names []string
	References(inv, "Route.Scope", func(r Ref) {
		if r.Value == scope {
			names = append(names, r.ownerID)
		}
	})
	return names
}

// hostProblems is every node whose host names no declared host.
func hostProblems(inv *inventory.Root) []diag.Problem {
	var out []diag.Problem
	References(inv, "Node.Host", func(r Ref) {
		if _, ok := inv.Hosts[r.Value]; !ok {
			out = append(out, referenceProblem("%s: host %q does not exist", r.File, r.Value))
		}
	})
	return out
}
