package migrate

import (
	"slices"
	"testing"

	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

func TestMigrationNodeRenameRequalifiesProcessMembers(t *testing.T) {
	members := []string{"node-1/app-a", "node-1/app-b"}
	inv := (&inventory.Root{Nodes: []inventory.Node{{ID: "node-1", Instances: []inventory.Instance{
		{ID: "node-1/app-a", Name: "app-a", Process: "program-a"},
		{ID: "node-1/app-b", Name: "app-b", Process: "program-a"},
	}, ProcessDecls: map[string]inventory.ProcessDecl{"program-a": {}}}}})
	source := inv
	inv = inv.Clone()
	renameMigrationNode(inv, 0, "node-2")
	process := resolve.Resolve(inv).Processes("node-2")[0]
	if !slices.Equal(process.Members, []string{"node-2/app-a", "node-2/app-b"}) {
		t.Fatalf("renamed process references old members: %v", process.Members)
	}
	if got := resolve.Resolve(source).Processes("node-1")[0].Members; !slices.Equal(got, members) {
		t.Fatalf("rename mutated the source snapshot: %v", got)
	}
	if inv.Routes != nil {
		t.Fatal("rename changed an absent routes file into an empty route table")
	}
}

func TestMigrationInstanceRenameUpdatesProcessMembers(t *testing.T) {
	for _, targetNode := range []string{"node-1", "node-2"} {
		t.Run(targetNode, func(t *testing.T) {
			hops := []string{"node-1/app-a:main"}
			dials := map[string]string{"backend": "node-1/app-a:main"}
			inv := &inventory.Root{Nodes: []inventory.Node{
				{ID: "node-1", Instances: []inventory.Instance{
					{ID: "node-1/app-a", Name: "app-a", Service: "example", Process: "program-a"},
					{ID: "node-1/app-b", Name: "app-b", Service: "example", Process: "program-a"},
				}, ProcessDecls: map[string]inventory.ProcessDecl{"program-a": {Service: "example"}}},
				{ID: "node-3", Instances: []inventory.Instance{{ID: "node-3/client", Dials: dials}}},
			}, Routes: map[string]inventory.Route{"entry": {Hops: hops}}}
			inv = inv.Clone()
			renameMigrationNode(inv, 0, targetNode)
			g := resolve.Resolve(inv)
			if _, _, err := renameMigrationInstances(inv, g, 0, inv.Nodes[0].ID, []Rename{{From: "app-a", To: "app-c"}}); err != nil {
				t.Fatal(err)
			}
			process := resolve.Resolve(inv).Processes(targetNode)[0]
			if !slices.Equal(process.Members, []string{targetNode + "/app-c", targetNode + "/app-b"}) {
				t.Fatalf("process references stale members: %v", process.Members)
			}
			if inv.Routes["entry"].Hops[0] != targetNode+"/app-c:main" || inv.Nodes[1].Instances[0].Dials["backend"] != targetNode+"/app-c:main" {
				t.Fatal("member rename did not update typed route and dial references")
			}
			if hops[0] != "node-1/app-a:main" || dials["backend"] != "node-1/app-a:main" {
				t.Fatal("member rename mutated the source snapshot")
			}
		})
	}
}
