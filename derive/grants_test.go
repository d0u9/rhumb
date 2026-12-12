package derive

import (
	"testing"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

func TestUpstreamAccessPrincipal(t *testing.T) {
	for _, tc := range []struct {
		name, binding, derived, accounts string
		forwards                         bool
		want                             Principal
	}{
		{name: "ordinary", want: Principal{Kind: PrincipalInstance, ID: "node-1/client", Group: "node-1/client", Slot: "default", Name: "node-1-client"}},
		{name: "bound", binding: "alice", want: Principal{Kind: PrincipalUser, ID: "alice/default", Group: "alice", Slot: "default", Name: "alice-login-default"}},
		{name: "bound person account", binding: "alice", accounts: confgen.AccountsPerson, want: Principal{Kind: PrincipalUser, ID: "alice/default", Group: "alice", Slot: "default", Name: "alice-login"}},
		{name: "unknown binding fallback", binding: "nobody", want: Principal{Kind: PrincipalInstance, ID: "node-1/client", Group: "node-1/client", Slot: "default", Name: "node-1-client"}},
		{name: "managed derived", derived: "node-2", want: Principal{Kind: PrincipalUser, ID: "alice/laptop", Group: "alice", Slot: "laptop", Name: "alice-login-laptop"}},
		{name: "unmanaged derived", derived: "alice", want: Principal{Kind: PrincipalUser, ID: "alice/default", Group: "alice", Slot: "default", Name: "alice-login-default"}},
		{name: "forwarder B7", forwards: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inv := &inventory.Root{
				Networks: []string{"internet"}, Universal: "internet",
				Nodes: []inventory.Node{
					{ID: "node-1", Networks: inventory.Networks{"internet": "192.0.2.10"}, Instances: []inventory.Instance{
						{ID: "node-1/client", Service: "example-client", Principal: tc.binding, Ports: inventory.PortsOf(map[string]int{"local": 1080})},
						{ID: "node-1/server", Service: "example-server", Ports: inventory.PortsOf(map[string]int{"users": 8443})},
					}},
					{ID: "node-2", Owner: "alice", Credential: "laptop"},
				},
				Users: map[string]inventory.User{"alice": {Username: "alice-login", Access: []string{"entry"}, Credentials: map[string]inventory.Credential{"default": {}, "laptop": {}}}},
				Routes: map[string]inventory.Route{
					"out":   {Hops: []string{"node-1/client:local", "node-1/server:users"}},
					"entry": {Hops: []string{"node-1/server:users"}},
				},
			}
			manifests := map[string]confgen.Manifest{
				"example-client": {Auth: confgen.AuthNone, Forwards: tc.forwards},
				"example-server": {Auth: confgen.AuthPerPrincipal, Exports: []string{"example-export"}, Accounts: tc.accounts},
			}
			model, err := deriveInventory(inv, manifests)
			if err != nil {
				t.Fatal(err)
			}
			var edge *Edge
			for i := range model.edges {
				e := &model.edges[i]
				if tc.derived == "" && e.From.Instance == "node-1/client" {
					edge = e
					break
				}
				if tc.derived != "" {
					for _, ci := range model.exportInstances {
						if e.FromInstance == ci.ID && (ci.Node == tc.derived || ci.Node == "" && ci.User == tc.derived) {
							edge = e
							break
						}
					}
				}
				if edge != nil {
					break
				}
			}
			if edge == nil {
				t.Fatal("no matching edge")
			}
			got, ok := model.UpstreamAccess(*edge)
			if tc.forwards {
				if ok {
					t.Fatalf("forwarder holds an upstream grant: %+v", got)
				}
				return
			}
			want := Access{Principal: tc.want, Instance: "node-1/server", Port: "users"}
			if !ok || !sameAccess(got, want) {
				t.Fatalf("UpstreamAccess = %+v,%v; want %+v,true", got, ok, want)
			}
			// Querying a copied edge must retain the same generated grant.
			copy := *edge
			if again, ok := model.UpstreamAccess(copy); !ok || !sameAccess(again, want) {
				t.Fatalf("copied edge = %+v,%v", again, ok)
			}
			if _, ok := model.UpstreamAccess(Edge{}); ok {
				t.Fatal("nil edge has a grant")
			}
		})
	}
}

func TestDialAccess(t *testing.T) {
	inv := &inventory.Root{Nodes: []inventory.Node{{ID: "node-1", Instances: []inventory.Instance{
		{ID: "node-1/client", Service: "example-client", Dials: map[string]string{"example": "node-1/server:users"}},
		{ID: "node-1/server", Service: "example-server", Ports: inventory.PortsOf(map[string]int{"users": 8443})},
	}}}}
	for _, auth := range []string{confgen.AuthNone, confgen.AuthPerPrincipal} {
		t.Run(auth, func(t *testing.T) {
			model, err := deriveInventory(inv, map[string]confgen.Manifest{"example-server": {Auth: auth}})
			if err != nil {
				t.Fatal(err)
			}
			hop := resolve.Hop{Instance: "node-1/server", Port: "users"}
			got, ok := model.DialAccess("node-1/client", "example", hop)
			if auth == confgen.AuthNone {
				if ok {
					t.Fatalf("unauthenticated port has grant: %+v", got)
				}
				return
			}
			want := Access{Instance: hop.Instance, Port: hop.Port, Principal: Principal{Kind: PrincipalInstance, ID: "node-1/client", Name: "node-1-client", Group: "node-1/client", Slot: "default"}}
			if !ok || !sameAccess(got, want) {
				t.Fatalf("DialAccess = %+v,%v; want %+v", got, ok, want)
			}
			if _, ok := model.DialAccess("node-1/other", "example", hop); ok {
				t.Fatal("another instance holds the grant")
			}
			if _, ok := model.DialAccess("node-1/client", "example", resolve.Hop{Instance: hop.Instance, Port: "other"}); ok {
				t.Fatal("another port has the grant")
			}
			// The written dial takes credential none from the service's
			// dial of the same name, and grants nothing.
			none := confgen.Manifest{Dials: map[string]confgen.DialDecl{"example": {Credential: confgen.CredentialNone}}}
			model, err = deriveInventory(inv, map[string]confgen.Manifest{"example-server": {Auth: auth}, "example-client": none})
			if err != nil {
				t.Fatal(err)
			}
			if got, ok := model.DialAccess("node-1/client", "example", hop); ok {
				t.Fatalf("address-only dial has grant: %+v", got)
			}
		})
	}
}

func sameAccess(a, b Access) bool {
	return a.Principal == b.Principal && a.Instance == b.Instance && a.Port == b.Port
}
