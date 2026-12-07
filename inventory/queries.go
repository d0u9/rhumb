package inventory

import (
	"iter"
	"maps"
	"slices"
)

// User returns the authored record for name.
func (r *Root) User(name string) (User, bool) {
	value, ok := r.Users[name]
	return value, ok
}

// Host returns the authored record for name.
func (r *Root) Host(name string) (Host, bool) {
	value, ok := r.Hosts[name]
	return value, ok
}

// Route returns the authored record for name.
func (r *Root) Route(name string) (Route, bool) {
	value, ok := r.Routes[name]
	return value, ok
}

// RouteOpened reports whether any credential of any user opens route.
func (r *Root) RouteOpened(route string) bool {
	for _, u := range r.Users {
		for _, credential := range u.CredentialNames() {
			if u.OpensRoute(credential, route) {
				return true
			}
		}
	}
	return false
}

// UserNames lists the user identifiers.
func (r *Root) UserNames() iter.Seq[string] { return maps.Keys(r.Users) }

// NetworkNames lists networks in preference order.
func (r *Root) NetworkNames() iter.Seq[string] { return slices.Values(r.Networks) }

func (r *Root) Network(name string) Network {
	network := r.NetworkInfo[name]
	network.Name = name
	return network
}

// UsableNodes lists parsed nodes whose optional host can be found.
func (r *Root) UsableNodes() []Node {
	var nodes []Node
	for _, node := range r.Nodes {
		if _, found := r.Host(node.Host); node.Broken == "" && (node.Host == "" || found) {
			nodes = append(nodes, node)
		}
	}
	return nodes
}

// Standalone lists every host no authored node refers to, then every
// device: what stands on its own, outside any node.
func (r *Root) Standalone() []Attached {
	bound := map[string]bool{}
	for _, node := range r.Nodes {
		bound[node.Host] = true
	}
	return slices.DeleteFunc(r.Attached(), func(a Attached) bool { return bound[a.Key] })
}

// NetworksOf is every network the host or device key has an address, an
// endpoint or a reach on, sorted.
func (r *Root) NetworksOf(key string) []string {
	names := map[string]bool{}
	if a, ok := r.AttachedByKey(key); ok {
		for _, i := range a.Interfaces {
			for _, address := range i.Addresses {
				names[address.Network] = true
			}
		}
	}
	h := r.Hosts[key]
	for network := range h.Endpoints {
		names[network] = true
	}
	for _, network := range h.Reaches {
		names[network] = true
	}
	delete(names, "")
	return slices.Sorted(maps.Keys(names))
}

// NodeByID returns the first authored record with the given identifier.
func (r *Root) NodeByID(id string) (Node, bool) {
	index := slices.IndexFunc(r.Nodes, func(node Node) bool { return node.ID == id })
	if index == -1 {
		return Node{}, false
	}
	return r.Nodes[index], true
}

// NodeBySourceKey looks up a node by its ID, using the source path for records
// that failed loading before an ID could be read.
func (r *Root) NodeBySourceKey(key string) (Node, bool) {
	var result Node
	found := false
	for _, node := range r.Nodes {
		if node.ID != "" && node.ID == key || node.ID == "" && node.Path == key {
			result, found = node, true
		}
	}
	return result, found
}

// UserDevices reports the owned node IDs and credentials no device uses.
func (r *Root) UserDevices(user string) (nodes, carried []string) {
	used := make(map[string]bool)
	for _, node := range r.Nodes {
		if node.Owner == user {
			nodes = append(nodes, node.ID)
			used[node.CredentialOr()] = true
		}
	}
	slices.Sort(nodes)
	record, _ := r.User(user)
	for _, name := range record.CredentialNames() {
		if !used[name] {
			carried = append(carried, name)
		}
	}
	return nodes, carried
}

// ContainerNetworks lists distinctly named container networks in authored
// order across healthy nodes, keeping the first occurrence of each name.
func (r *Root) ContainerNetworks() iter.Seq[ContainerNetwork] {
	return func(yield func(ContainerNetwork) bool) {
		seen := make(map[string]bool)
		for _, node := range r.Nodes {
			if node.Broken != "" {
				continue
			}
			for _, network := range node.Containers {
				if !seen[network.Name] {
					seen[network.Name] = true
					if !yield(network) {
						return
					}
				}
			}
		}
	}
}
