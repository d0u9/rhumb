// Package validate checks an inventory and its derivation against the rules
// in docs/inventory.md#validation. Each rule is one function,
// contributing zero or more Issues; Check runs all of them and returns
// everything found, rather than stopping at the first problem.
//
// It is a pure function of already-loaded, already-derived values — the
// same inventory.Root, confgen.Manifest set and derive.Model the rest of
// rhumb works with — and touches no filesystem itself.
package validate

import (
	"maps"
	"slices"

	"github.com/d0u9/rhumb/inventory"
)

// Issue is one validation failure, naming what it read and where.
type Issue struct {
	Message string
}

func (i Issue) Error() string { return i.Message }

// instRef is one authored instance, with the node it was found on.
type instRef struct {
	nodeID string
	inst   inventory.Program
}

// credentialsCarriedThemselves returns the credentials this person keeps that
// none of their devices names. Their files are written for the person rather
// than for a device, and are dialed from a machine this inventory does not
// model. Someone with no device file at all is this case for every credential
// they keep.
func credentialsCarriedThemselves(inv *inventory.Root, key string, user inventory.User) []string {
	named := map[string]bool{}
	for _, n := range inv.Nodes {
		if n.Broken == "" && n.Owner == key {
			named[n.CredentialOr()] = true
		}
	}
	var out []string
	for _, credential := range user.CredentialNames() {
		if !named[credential] {
			out = append(out, credential)
		}
	}
	return out
}

// carriedNetworks is every network a user's carried credentials that open
// routeName can dial on: the universal network, then each credential's
// `reaches`, without repeats.
func carriedNetworks(universal string, user inventory.User, carried []string, routeName string) []string {
	var out []string
	if universal != "" {
		out = append(out, universal)
	}
	for _, credential := range carried {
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

// deployKeys is an instance's deploy mapping's own keys, sorted, so an
// inventory with two problems reports them in the same order every time.
// Only the top level is read: what a key's value holds belongs to the
// deployment tool, and guessing at a nested `ports` would report a
// service's own legitimate configuration.
func deployKeys(deploy map[string]any) []string {
	if len(deploy) == 0 {
		return []string{}
	}
	return slices.Sorted(maps.Keys(deploy))
}
