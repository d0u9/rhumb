package derive

import (
	"testing"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

// Each member of a shared entrance has a certificate of its own. A client
// follows the name to the member DNS selects, so it is that one's it meets.
func TestCertificateMet_AtASharedEntrance(t *testing.T) {
	for _, active := range []string{"a/front", "b/other"} {
		inv := ingressFixture()
		inv.Universal = "lan"
		inv.Nodes[0].Instances[0].ActiveIngress = active
		inv.Users = map[string]inventory.User{"alice": {Access: []string{"site"}, Export: "share"}}
		m, err := Derive(resolve.Resolve(inv), map[string]confgen.Manifest{
			"proxy": {Downstreams: confgen.DownstreamsMany, Auth: confgen.AuthNone, Exports: []string{"share"},
				Self: confgen.SelfDecls{"front": {Secret: confgen.Secret{Kind: confgen.KindCertificate}}}},
			"app": {Auth: confgen.AuthNone},
		})
		if err != nil {
			t.Fatal(err)
		}
		checked := false
		for e := range m.Edges() {
			if m.EdgeSource(e).Kind != SourceRouteUser {
				continue
			}
			checked = true
			met, err := m.CertificateMet(e, confgen.UpstreamDecl{})
			if err != nil || met == nil || met.Instance != active {
				t.Errorf("with %s active the client meets %v, %v", active, met, err)
			}
		}
		if !checked {
			t.Error("no edge from a client")
		}
	}
}

func TestCertificateMet_WhereNothingAnswers(t *testing.T) {
	inv := &inventory.Root{Nodes: []inventory.Node{{ID: "a", Instances: []inventory.Instance{
		{ID: "a/client", Service: "client", Ports: inventory.Ports{"in": {Number: 1001}}},
		{ID: "a/relay", Service: "relay", Ports: inventory.Ports{"in": {Number: 1002}}},
	}}}, Routes: map[string]inventory.Route{"dead": {Hops: []string{"a/client:in", "a/relay:in"}}}}
	m, err := Derive(resolve.Resolve(inv), map[string]confgen.Manifest{"client": {Auth: confgen.AuthNone}, "relay": {Auth: confgen.AuthNone, Forwards: true}})
	if err != nil {
		t.Fatal(err)
	}
	edges := 0
	for e := range m.Edges() {
		edges++
		if met, err := m.CertificateMet(e, confgen.UpstreamDecl{Optional: true}); err == nil {
			t.Errorf("met %v, want an error naming the route", met)
		}
	}
	if edges != 1 {
		t.Errorf("%d edges, want one", edges)
	}
}
