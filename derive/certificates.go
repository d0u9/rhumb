package derive

import (
	"fmt"
	"slices"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

// SelfRefs is every secret of its own a program holds, by name, and by key for
// a set, in the order of its tree. A set none of whose keys it names is absent.
func SelfRefs(manifest confgen.Manifest, program inventory.Program) []inventory.SelfRef {
	keys := program.SelfKeys()
	var out []inventory.SelfRef
	for _, name := range program.SelfNames(manifest.Self.Names()) {
		if !manifest.Self[name].Set {
			out = append(out, inventory.SelfRef{Name: name})
			continue
		}
		for _, key := range keys[name] {
			out = append(out, inventory.SelfRef{Name: name, Key: key})
		}
	}
	return out
}

// Certificate is one certificate among an instance's own secrets.
type Certificate struct {
	Instance string
	Ref      inventory.SelfRef
}

// Certificates is each certificate an instance holds.
func (m *Model) Certificates(instance string) []Certificate {
	program, _, ok := m.g.Program(instance, resolve.SkipBroken)
	manifest, found := m.ManifestOf(instance)
	if !ok || !found {
		return nil
	}
	var out []Certificate
	for _, ref := range SelfRefs(manifest, *program) {
		if manifest.Self[ref.Name].KindName() == confgen.KindCertificate {
			out = append(out, Certificate{instance, ref})
		}
	}
	return out
}

// AllCertificates is each certificate any instance holds, in node order.
func (m *Model) AllCertificates() []Certificate {
	var out []Certificate
	for _, n := range m.g.Inventory().Nodes {
		if n.Broken != "" {
			continue
		}
		for program := range m.g.Programs(n) {
			out = append(out, m.Certificates(program.ID)...)
		}
	}
	return out
}

// CertificateMet is the certificate e's caller meets, asked for as want
// declares: that of the instance the connection ends at. It is nil when there
// is none and want is optional. Nothing says which of several is meant, so
// they are an error either way. The error completes "needs".
func (m *Model) CertificateMet(e Edge, want confgen.UpstreamDecl) (*Certificate, error) {
	end := m.connectionEnd(e)
	if end == "" {
		return nil, fmt.Errorf("the certificate of route %q, which ends at no hop that answers", e.Route)
	}
	held := m.Certificates(end)
	switch {
	case len(held) == 1:
		return &held[0], nil
	case len(held) > 1:
		return nil, fmt.Errorf("the certificate of %s, which holds %d", end, len(held))
	case want.Optional:
		return nil, nil
	}
	return nil, fmt.Errorf("the certificate of %s, which holds none", end)
}

// connectionEnd is the instance that answers what e's caller opens: the first
// at or after e.To that does not forward bytes, or empty when there is none. It
// is nearer than Terminal behind a proxy that ends the connection and passes
// its caller's identity on. A caller dials a shared entrance by a name, which
// leads to the member selected for DNS, so that member answers.
func (m *Model) connectionEnd(e Edge) string {
	hops := []resolve.Hop{e.To}
	if all := m.g.Hops(e.Route); slices.Contains(all, e.To) {
		hops = all[slices.Index(all, e.To):]
	}
	for _, hop := range hops {
		if manifest, _ := m.ManifestOf(hop.Instance); manifest.Forwards {
			continue
		}
		if hop == e.To {
			return m.dnsEntrance(Entrance{Hop: hop}).Hop.Instance
		}
		return hop.Instance
	}
	return ""
}
