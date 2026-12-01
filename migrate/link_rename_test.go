package migrate

import (
	"testing"

	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

func linkRenameInventory() *inventory.Root {
	return &inventory.Root{
		Nodes: []inventory.Node{
			{ID: "host-a", Instances: []inventory.Instance{{Program: inventory.Program{Name: "example-a", ID: "host-a/example-a"}}}},
			{ID: "host-b", Instances: []inventory.Instance{{Program: inventory.Program{Name: "example-b", ID: "host-b/example-b", Ports: inventory.PortsOf(map[string]int{"main": 1234})}}}},
		},
		Links: map[string]inventory.Link{"l1": {From: "host-a/example-a", To: "host-b/example-b:main"}},
	}
}

func TestRenameLinkInstance(t *testing.T) {
	inv := linkRenameInventory()
	g := resolve.Resolve(inv)
	if _, _, err := renameMigrationInstances(inv, g, 1, "host-b", []Rename{{From: "example-b", To: "example-new"}}); err != nil {
		t.Fatal(err)
	}
	if err := resolve.Resolve(inv).LinkError("l1"); err != nil {
		t.Fatal(err)
	}
	if got := inv.Links["l1"].To; got != "host-b/example-new:main" {
		t.Fatalf("to = %q", got)
	}
}

func TestRenameLinkNode(t *testing.T) {
	inv := linkRenameInventory()
	renameMigrationNode(inv, 1, "host-c")
	if err := resolve.Resolve(inv).LinkError("l1"); err != nil {
		t.Fatal(err)
	}
	if got := inv.Links["l1"].To; got != "host-c/example-b:main" {
		t.Fatalf("to = %q", got)
	}
}
