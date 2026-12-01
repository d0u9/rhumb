package engine

import (
	"cmp"
	"slices"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/secretstore"
)

// ImpliedSecrets computes every secret path a derivation implies: one file per
// (principal, port) grant for a role whose auth is per-principal, plus one
// <instance>/self/<name> file for every name in its role's own list. A role's
// shared names one of those, so it implies nothing on its own.
func ImpliedSecrets(inv *inventory.Root, manifests map[string]confgen.Manifest, model *derive.Model) []secretstore.Path {
	seen := map[secretstore.Path]bool{}
	var out []secretstore.Path
	add := func(p secretstore.Path) {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}

	roleOf := map[string]confgen.Manifest{} // instance ID -> its service's manifest
	for _, n := range inv.Nodes {
		if n.Broken != "" {
			continue
		}
		for _, inst := range n.Instances {
			if inst.Service == "" {
				continue // an override, not a real instance.
			}
			manifest, ok := manifests[inst.Service]
			if !ok {
				continue
			}
			roleOf[inst.ID] = manifest
			for _, p := range SelfSecrets(manifest, inst.ID, inst) {
				add(p)
			}
		}
	}

	for _, g := range model.Grants {
		if !derive.PortAuthenticates(roleOf[g.Instance], model, g.Instance, g.Port) {
			continue
		}
		add(secretstore.Path{Instance: g.Instance, Port: g.Port, Group: g.Principal.Group, Name: g.Principal.Slot})
	}

	slices.SortFunc(out, func(a, b secretstore.Path) int { return cmp.Compare(a.String(), b.String()) })
	return out
}

// SecretShape returns the shape one path's value takes, and whether rhumb
// generates it at all. A principal's credential takes the service's own
// Secret block; one of an instance's own takes its declaration's, falling
// back to the service's, and a field takes the field's. A confgen.KindOpaque
// shape is never generated: see confgen.KindOpaque.
func SecretShape(inv *inventory.Root, manifests map[string]confgen.Manifest, p secretstore.Path) (confgen.Secret, bool) {
	var manifest confgen.Manifest
	found := false
	for _, n := range inv.Nodes {
		for _, inst := range n.Instances {
			if inst.ID == p.Instance {
				manifest, found = manifests[inst.Service], true
			}
		}
	}
	if !found || p.Port != secretstore.SelfPort {
		return manifest.Secret, manifest.Secret.Kind != confgen.KindOpaque
	}
	decl, ok := manifest.Self[p.Name]
	if !ok {
		return manifest.Secret, manifest.Secret.Kind != confgen.KindOpaque
	}
	shape := decl.Secret
	if p.Field != "" {
		if field, ok := decl.Fields[p.Field]; ok {
			shape = field
		}
	}
	if shape.Kind == "" && shape.Bytes == 0 {
		shape = manifest.Secret
	}
	return shape, shape.Kind != confgen.KindOpaque
}

// SelfSecrets is every path one instance's own secrets imply, in tree order.
func SelfSecrets(manifest confgen.Manifest, id string, inst inventory.Instance) []secretstore.Path {
	keys := inst.SelfKeys()
	var out []secretstore.Path
	for _, name := range inst.SelfNames(manifest.Self.Names()) {
		decl := manifest.Self[name]
		leaves := func(key string) {
			fields := decl.FieldNames()
			if len(fields) == 0 {
				out = append(out, secretstore.Path{Instance: id, Port: secretstore.SelfPort, Name: name, Key: key})
				return
			}
			for _, field := range fields {
				out = append(out, secretstore.Path{Instance: id, Port: secretstore.SelfPort, Name: name, Key: key, Field: field})
			}
		}
		if !decl.Set {
			leaves("")
			continue
		}
		for _, key := range keys[name] {
			leaves(key)
		}
	}
	return out
}

// GeneratedSecrets splits missing into paths GenerateSecrets would write
// and paths it would leave alone: a confgen.KindOpaque shape is a private
// key or a vendor's keyfile, which nothing here can invent. Both are returned in the
// order given, so a caller can say what it is about to write before writing
// it, and name the rest as still missing.
func GeneratedSecrets(inv *inventory.Root, manifests map[string]confgen.Manifest, missing []secretstore.Path) (generated, opaque []secretstore.Path) {
	for _, p := range missing {
		if _, ok := SecretShape(inv, manifests, p); ok {
			generated = append(generated, p)
		} else {
			opaque = append(opaque, p)
		}
	}
	return generated, opaque
}

// GenerateSecrets writes every generated path in missing under root.
func GenerateSecrets(root string, missing []secretstore.Path, inv *inventory.Root, manifests map[string]confgen.Manifest) error {
	return secretstore.Generate(root, missing, func(p secretstore.Path) (confgen.Secret, bool) {
		return SecretShape(inv, manifests, p)
	})
}
