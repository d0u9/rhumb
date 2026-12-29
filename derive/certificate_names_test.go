package derive

import (
	"slices"
	"testing"

	"github.com/d0u9/rhumb/inventory"
)

// A program behind a proxy is reached at the names its own ports publish and at
// the one a route selects for it. Its certificate holds them all, each once and
// in an order that does not depend on the ports'.
func TestCertificateNames(t *testing.T) {
	inv := ingressFixture()
	front, app := &inv.Nodes[0].Instances[0], &inv.Nodes[0].Instances[1]
	// A route selects among the names its entrance publishes.
	front.Ports["in"] = inventory.Port{Number: 443, Published: "front.example.com", Names: []string{"front.example.com", "route.example.com"}}
	app.Ports["web"] = inventory.Port{Number: 8010, Published: "own.example.com", Names: []string{"own.example.com", "also.example.com"}}
	app.Ports["admin"] = inventory.Port{Number: 8011, Published: "own.example.com", Names: []string{"own.example.com"}}
	inv.Routes["site"] = inventory.Route{Name: "route.example.com", Hops: []string{"a/front:in", "a/app:web"}}
	m, err := ingressModel(inv)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := m.CertificateNames("a/app"), []string{"also.example.com", "own.example.com", "route.example.com"}; !slices.Equal(got, want) {
		t.Errorf("names = %v, want %v", got, want)
	}

	app.Ports = inventory.Ports{"web": {Number: 8010}}
	inv.Routes = nil
	if m, err = ingressModel(inv); err != nil {
		t.Fatal(err)
	}
	if got, want := m.CertificateNames("a/app"), []string{"app"}; !slices.Equal(got, want) {
		t.Errorf("names of a program published nowhere = %v, want %v", got, want)
	}
}
