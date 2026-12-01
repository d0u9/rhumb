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
			m := Renderer{Data: Loaded{Inv: &inventory.Root{Nodes: []inventory.Node{{
				ID: "node-1", Broken: broken, Instances: []inventory.Instance{{
					ID: "node-1/app", Service: service, Ports: inventory.Ports{"web": {Self: []string{"example-key"}}},
				}},
			}}}}}
			m.Data.Resolved = resolve.Resolve(m.Data.Inv)
			t.Run(broken+"/"+service, func(t *testing.T) {
				inst := m.InstanceByID("node-1/app")
				real, node := m.realInstance("node-1/app")
				if inst == nil || real != inst || node.ID != "node-1" || node.Broken != broken {
					t.Fatalf("lookup lost authored data: %v %v %+v", inst, real, node)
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
