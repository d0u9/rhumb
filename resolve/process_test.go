package resolve

import (
	"fmt"
	"slices"
	"testing"

	"github.com/d0u9/rhumb/inventory"
)

func TestProcessesOf_SelfNarrowsTheProcess(t *testing.T) {
	node := inventory.Node{
		ID: "host-a",
		ProcessDecls: map[string]inventory.ProcessDecl{
			"proc-a": {Service: "svc", Self: map[string][]string{"key-a": nil}},
			"proc-b": {Service: "svc"},
		},
		Instances: []inventory.Instance{
			{ID: "host-a/inst-a", Service: "member", Process: "proc-a", Ports: inventory.PortsOf(map[string]int{"pa": 1000})},
			{ID: "host-a/inst-b", Service: "member", Process: "proc-b", Ports: inventory.PortsOf(map[string]int{"pb": 1001})},
		},
	}
	declared := []string{"key-a", "key-b"}
	got := map[string][]string{}
	for _, proc := range processesOf(node) {
		got[proc.Name] = proc.SelfNames(declared)
	}
	if fmt.Sprint(got["proc-a"]) != "[key-a]" {
		t.Fatalf("proc-a holds %v, want only key-a", got["proc-a"])
	}
	if fmt.Sprint(got["proc-b"]) != "[key-a key-b]" {
		t.Fatalf("proc-b holds %v, want every declared name", got["proc-b"])
	}
}

// A process holds its members' IDs and ports; a broken node has none.
func TestProcessesOf_MembersAndPorts(t *testing.T) {
	node := inventory.Node{
		ID:           "host-a",
		ProcessDecls: map[string]inventory.ProcessDecl{"example-group": {Service: "example-service"}},
		Instances: []inventory.Instance{
			{ID: "host-a/example-member", Service: "example-service", Process: "example-group", Ports: inventory.PortsOf(map[string]int{"web": 8081})},
		},
	}
	p := processesOf(node)
	if len(p) != 1 || p[0].ID != "host-a/example-group" || p[0].Ports["web"].Number != 8081 ||
		!slices.Equal(p[0].Members, []string{"host-a/example-member"}) {
		t.Fatalf("process did not keep its member and port: %+v", p)
	}
	node.Broken = "bad yaml"
	if p := processesOf(node); p != nil {
		t.Fatalf("broken node has processes: %+v", p)
	}
}
