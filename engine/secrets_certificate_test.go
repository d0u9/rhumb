package engine

import (
	"crypto/tls"
	"path/filepath"
	"slices"
	"testing"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/secretstore"
)

// The pair is implied, generated and read back like any other own secret, for
// the names the inventory publishes the instance at.
func TestGenerateSecrets_Certificate(t *testing.T) {
	for _, tc := range []struct {
		name  string
		ports map[string]inventory.Port
		want  []string
	}{
		{"published", map[string]inventory.Port{
			"web":   {Number: 8443, Published: "b.example.com", Names: []string{"b.example.com"}},
			"admin": {Number: 9443, Published: "a.example.com", Names: []string{"a.example.com"}},
		}, []string{"a.example.com", "b.example.com"}},
		{"not published", map[string]inventory.Port{"web": {Number: 8443}}, []string{"app"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inv := &inventory.Root{Nodes: []inventory.Node{{ID: "node-1", Instances: []inventory.Instance{{
				ID: "node-1/app", Service: "example", Ports: tc.ports, Self: map[string][]string{"tls": {"main"}},
			}}}}}
			manifests := map[string]confgen.Manifest{"example": {Auth: confgen.AuthNone, Self: confgen.SelfDecls{
				"tls": {Secret: confgen.Secret{Kind: confgen.KindCertificate}, Set: true},
			}}}
			model := mustDerive(t, inv, manifests)
			implied := ImpliedSecrets(model)
			dir := filepath.Join("node-1", "app", "self", "tls", "main")
			if len(implied) != 2 || implied[0].String() != dir+"/cert" || implied[1].String() != dir+"/key" {
				t.Fatalf("implied = %v, want the certificate and its key", implied)
			}
			root := t.TempDir()
			if err := GenerateSecrets(root, implied, model, manifests); err != nil {
				t.Fatal(err)
			}
			pair, err := tls.LoadX509KeyPair(filepath.Join(root, dir, "cert"), filepath.Join(root, dir, "key"))
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(pair.Leaf.DNSNames, tc.want) {
				t.Errorf("names = %v, want %v", pair.Leaf.DNSNames, tc.want)
			}
			res, err := secretstore.Sync(root, implied)
			if err != nil || len(res.Missing)+len(res.Orphaned) != 0 {
				t.Errorf("Sync = %+v, %v; want nothing missing or orphaned", res, err)
			}
		})
	}
}
