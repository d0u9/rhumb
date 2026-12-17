package resolve

import (
	"fmt"

	"github.com/d0u9/rhumb/inventory"
)

// Ingress holds qualified instance references checked against the graph.
type Ingress struct{ Source, Active, BackendFor string }

func (g *Graph) Ingress(id string) Ingress { return g.ingress[id] }

func (g *Graph) resolveIngress() {
	g.ingress = map[string]Ingress{}
	for _, field := range []struct {
		key    inventory.Field
		assign func(*Ingress, string)
	}{
		{"Instance.IngressSource", func(i *Ingress, id string) { i.Source = id }},
		{"Instance.ActiveIngress", func(i *Ingress, id string) { i.Active = id }},
		{"Instance.BackendFor", func(i *Ingress, id string) { i.BackendFor = id }},
	} {
		References(g.inv, field.key, func(r Ref) {
			if g.indexError != nil {
				return
			}
			target, _, ok := g.Instance(r.Value, SkipBroken)
			if !ok {
				g.indexError = fmt.Errorf("%s: unknown instance %q", r.Where, r.Value)
				return
			}
			i := g.ingress[r.ownerID]
			field.assign(&i, target.ID)
			g.ingress[r.ownerID] = i
		})
	}
}
