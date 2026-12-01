package engine

import (
	"reflect"
	"testing"

	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

func TestInstanceLookupsRetainBrokenPolicy(t *testing.T) {
	for _, broken := range []string{"", "synthetic parse failure"} {
		for _, service := range []string{"example", ""} {
			node := inventory.Node{ID: "node-1", Broken: broken}
			ports := inventory.Ports{"web": {Self: []string{"example-key"}}}
			if service == "" {
				node.Overrides = []inventory.Override{{ID: "node-1/app", Ports: ports}}
			} else {
				node.Instances = []inventory.Instance{{ID: "node-1/app", Service: service, Ports: ports}}
			}
			m := Renderer{Data: Loaded{Inv: &inventory.Root{Nodes: []inventory.Node{node}}}}
			m.Data.Resolved = resolve.Resolve(m.Data.Inv)
			t.Run(broken+"/"+service, func(t *testing.T) {
				inst := m.programByID("node-1/app")
				if inst == nil || inst.ID != "node-1/app" || inst.Service != service {
					t.Fatalf("lookup lost authored data: %v", inst)
				}
				var want []string
				if broken == "" {
					want = []string{"example-key"}
				}
				if got := destinationSelf(m, "node-1/app", "web"); !reflect.DeepEqual(got, want) {
					t.Fatalf("destinationSelf=%v, want %v", got, want)
				}
				if service == "" {
					if _, err := m.memberFor("node-1/app"); err == nil {
						t.Fatal("override treated as a process member")
					}
				}
			})
		}
	}
}
