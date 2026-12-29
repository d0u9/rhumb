package engine

import (
	"cmp"
	"slices"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
	"github.com/d0u9/rhumb/secretstore"
)

// ImpliedSecrets computes every secret path a derivation implies: one file per
// (principal, port) grant for a role whose auth is per-principal, plus one
// <instance>/self/<name> file for every name in its role's own list. A role's
// shared names one of those, so it implies nothing on its own.
func ImpliedSecrets(model *derive.Model) []secretstore.Path {
	var out []secretstore.Path

	g := model.Resolved()
	for _, n := range g.Inventory().Nodes {
		if n.Broken != "" {
			continue
		}
		for inst := range g.Programs(n) {
			manifest, ok := model.ManifestOf(inst.ID)
			if !ok {
				continue
			}
			for _, p := range SelfSecrets(manifest, inst.ID, *inst) {
				out = append(out, p)
			}
		}
	}

	for a := range model.Accesses() {
		if !model.PortAuthenticates(a.Instance, a.Port) {
			continue
		}
		out = append(out, AccessPath(a))
	}

	slices.SortFunc(out, func(a, b secretstore.Path) int { return cmp.Compare(a.String(), b.String()) })
	return slices.Compact(out)
}

// SecretShape returns the shape one path's value takes, and whether rhumb
// generates it at all. A principal's credential takes the service's own
// Secret block; one of an instance's own takes its declaration's, falling
// back to the service's, and a field takes the field's. A confgen.KindOpaque
// shape is never generated: see confgen.KindOpaque.
func SecretShape(g *resolve.Graph, manifests map[string]confgen.Manifest, p secretstore.Path) (confgen.Secret, bool) {
	var manifest confgen.Manifest
	inst, _, found := g.Program(p.Instance, resolve.IncludeBroken)
	if found {
		manifest = manifests[inst.Service]
	}
	if !found || p.Port != secretstore.SelfPort {
		return manifest.Secret, manifest.Secret.Generated()
	}
	decl, ok := manifest.Self[p.Name]
	if !ok {
		return manifest.Secret, manifest.Secret.Generated()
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
	return shape, shape.Generated()
}

// SelfSecrets is every path one instance's own secrets imply, in tree order.
func SelfSecrets(manifest confgen.Manifest, id string, inst inventory.Program) []secretstore.Path {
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

// GeneratedSecrets splits missing, every missing path, into those
// GenerateSecrets would write and two it would not. An opaque path has the
// confgen.KindOpaque shape, a private key or a vendor's keyfile, which nothing
// here can invent. A blocked one is a file that others of its credential were
// made from, as a certificate is from its key, and one of those is still there:
// a new file would not match it, so GenerateSecrets refuses. All are returned
// in the order given, so a caller can say what it is about to write before
// writing it, and name the rest as still missing.
func GeneratedSecrets(g *resolve.Graph, manifests map[string]confgen.Manifest, missing []secretstore.Path) (generated, opaque, blocked []secretstore.Path) {
	for _, p := range missing {
		shape, ok := SecretShape(g, manifests, p)
		switch {
		case !ok:
			opaque = append(opaque, p)
		case slices.ContainsFunc(shape.MadeFrom(p.Field), func(file string) bool {
			made := p
			made.Field = file
			return !slices.Contains(missing, made)
		}):
			blocked = append(blocked, p)
		default:
			generated = append(generated, p)
		}
	}
	return generated, opaque, blocked
}

// GenerateSecrets writes every generated path in missing under root.
func GenerateSecrets(root string, missing []secretstore.Path, model *derive.Model, manifests map[string]confgen.Manifest) error {
	return secretstore.Generate(root, missing, func(p secretstore.Path) (secretstore.Request, bool) {
		shape, generated := SecretShape(model.Resolved(), manifests, p)
		return secretstore.Request{
			Shape: shape,
			Names: func() []string { return model.CertificateNames(p.Instance) },
		}, generated
	})
}
