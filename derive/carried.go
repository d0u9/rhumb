package derive

import (
	"slices"
)

// CarriedCredentials returns the credentials the user with key keeps that
// none of their devices names. Their files are written for the person rather
// than for a device, and are dialed from a machine this inventory does not
// model. Someone with no device file at all is this case for every credential
// they keep.
func (m *Model) CarriedCredentials(key string) []string {
	inv := m.g.Inventory()
	named := map[string]bool{}
	for _, n := range inv.Nodes {
		if n.Broken == "" && n.Owner == key {
			named[n.CredentialOr()] = true
		}
	}
	return slices.DeleteFunc(inv.Users[key].CredentialNames(), func(credential string) bool { return named[credential] })
}

// CarriedNetworks is every network the user with key's carried credentials
// that open routeName can dial on: the universal network, then each
// credential's `reaches`, without repeats.
func (m *Model) CarriedNetworks(key, routeName string) []string {
	inv := m.g.Inventory()
	user := inv.Users[key]
	var out []string
	if inv.Universal != "" {
		out = append(out, inv.Universal)
	}
	for _, credential := range m.CarriedCredentials(key) {
		if !user.OpensRoute(credential, routeName) {
			continue
		}
		for _, network := range user.Credentials[credential].Reaches {
			if !slices.Contains(out, network) {
				out = append(out, network)
			}
		}
	}
	return out
}
