// Package validate checks an inventory and its derivation against the rules
// in docs/inventory.md#validation. Each rule is one function,
// contributing zero or more Issues; Validate runs all of them and returns
// everything found, rather than stopping at the first problem.
//
// It is a pure function of already-loaded, already-derived values — the
// same inventory.Root, confgen.Manifest set and derive.Model the rest of
// rhumb works with — and touches no filesystem itself.
//
// Rule 15 (the secrets tree matching what the inventory implies, both
// directions) needs secretstore.Sync and is not here; doc's own words are
// "neither is fixed here". Rule 16 needs only a `.previous` file's
// modification time, which Validate takes as a plain value — the one
// concession to touching a filesystem, still made by the caller, not here.
package validate

import (
	"maps"
	"slices"
	"time"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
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

// Validate runs every rule in docs/inventory.md#validation but
// rule 15, against an inventory already loaded by inventory.Load, the
// service manifests it names, the derive.Model derive.Derive computed from
// both, and every .previous file's modification time — keyed by the path
// of the secret it is the previous value of, exactly what
// secretstore.PreviousModTimes returns — for rule 16. previous may be nil.

func Validate(g *resolve.Graph, manifests map[string]confgen.Manifest, exports map[string]confgen.Export, model *derive.Model, previous map[string]time.Time) []Issue {
	c := newCheckContext(g, manifests, exports, model, previous)
	for _, rule := range rules {
		rule.Check(c)
	}
	return c.issues
}
