package derive

import (
	"slices"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

// Certificates is each certificate an instance holds among its own secrets, by
// name, and by key for a set.
func (m *Model) Certificates(instance string) []inventory.SelfRef {
	inst, _, ok := m.g.Program(instance, resolve.SkipBroken)
	manifest, found := m.ManifestOf(instance)
	if !ok || !found {
		return nil
	}
	var out []inventory.SelfRef
	keys := inst.SelfKeys()
	for _, name := range inst.SelfNames(manifest.Self.Names()) {
		decl := manifest.Self[name]
		switch {
		case decl.KindName() != confgen.KindCertificate:
		case decl.Set:
			for _, key := range keys[name] {
				out = append(out, inventory.SelfRef{Name: name, Key: key})
			}
		default:
			out = append(out, inventory.SelfRef{Name: name})
		}
	}
	return out
}

// ConnectionEnd is the hop that answers what e's caller opens: the first at or
// after e.To that does not forward bytes, or the zero hop when there is none.
// It is nearer than Terminal behind a proxy that ends the connection and
// passes its caller's identity on.
func (m *Model) ConnectionEnd(e Edge) resolve.Hop {
	hops := []resolve.Hop{e.To}
	if all := m.g.Hops(e.Route); slices.Contains(all, e.To) {
		hops = all[slices.Index(all, e.To):]
	}
	for _, hop := range hops {
		if manifest, _ := m.ManifestOf(hop.Instance); !manifest.Forwards {
			return hop
		}
	}
	return resolve.Hop{}
}
