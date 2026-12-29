package derive

import (
	"strings"
	"testing"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/internal/platform"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

func dialInventory() *inventory.Root {
	return &inventory.Root{
		Nodes: []inventory.Node{
			{ID: "home", Networks: inventory.Networks{"lan": "10.0.0.2"}, Containers: []inventory.ContainerNetwork{{Name: "web", Subnet: "172.20.0.0/24"}}, Instances: []inventory.Instance{
				{ID: "home/digest", Service: "digest", Runtime: platform.Docker, Containers: map[string]string{"web": ""}},
				{ID: "home/rss", Service: "rss", Runtime: platform.Docker, Containers: map[string]string{"web": ""}, Ports: inventory.PortsOf(map[string]int{"web": 80})},
			}},
			{ID: "far", Networks: inventory.Networks{"lan": "10.0.0.3"}, Instances: []inventory.Instance{
				{ID: "far/rss", Service: "rss", Ports: inventory.PortsOf(map[string]int{"web": 80})},
			}},
		},
		Networks: []string{"lan"},
	}
}

var rssDial = confgen.DialDecl{Service: "rss", Port: "web"}

// TestServiceDial_InnermostScopeWins: an instance on the caller's container
// network is chosen over one elsewhere on the LAN.
func TestServiceDial_InnermostScopeWins(t *testing.T) {
	inv := dialInventory()
	got, err := serviceDial(resolve.Resolve(inv), inv.Nodes[0].Instances[0].Program, inv.Nodes[0], rssDial)
	if err != nil || got != "home/rss:web" {
		t.Fatalf("ServiceDial = %q, %v; want home/rss:web", got, err)
	}
}

// TestServiceDial_TwoInOneScopeIsAnError: with nothing nearer, two on the
// caller's node are ambiguous.
func TestServiceDial_TwoInOneScopeIsAnError(t *testing.T) {
	inv := dialInventory()
	inv.Nodes[0].Instances = append(inv.Nodes[0].Instances[:1],
		inventory.Instance{ID: "home/rss-a", Service: "rss", Ports: inventory.PortsOf(map[string]int{"web": 80})},
		inventory.Instance{ID: "home/rss-b", Service: "rss", Ports: inventory.PortsOf(map[string]int{"web": 81})})
	_, err := serviceDial(resolve.Resolve(inv), inv.Nodes[0].Instances[0].Program, inv.Nodes[0], rssDial)
	if err == nil || !strings.Contains(err.Error(), "home/rss-a, home/rss-b") {
		t.Fatalf("err = %v, want both candidates named", err)
	}
}

// TestServiceDial_StaysOnTheNode: the only candidate is on another node the
// caller reaches, and a dial does not leave its own.
func TestServiceDial_StaysOnTheNode(t *testing.T) {
	inv := dialInventory()
	inv.Nodes[0].Instances = inv.Nodes[0].Instances[:1]
	got, err := serviceDial(resolve.Resolve(inv), inv.Nodes[0].Instances[0].Program, inv.Nodes[0], rssDial)
	if err == nil || !strings.Contains(err.Error(), "runs on node home") {
		t.Fatalf("ServiceDial = %q, %v; want it to find none", got, err)
	}
}

// TestDeriveDials_KeepsAWrittenDial: a dial the instance writes wins, and
// deriving writes nothing into the inventory.
func TestDeriveDials_KeepsAWrittenDial(t *testing.T) {
	inv := dialInventory()
	inv.Nodes[0].Instances = append(inv.Nodes[0].Instances, inventory.Instance{ID: "home/rss-b", Service: "rss", Ports: inventory.PortsOf(map[string]int{"web": 81})})
	inv.Nodes[0].Instances[0].Dials = map[string]string{"rss": "home/rss-b:web"}
	digest := inv.Nodes[0].Instances[0].ID
	got, _ := deriveDials(testGraph(inv), map[string]confgen.Manifest{"digest": {Dials: map[string]confgen.DialDecl{"rss": rssDial}}})
	if hop := got[digest]["rss"]; hop.Instance != "home/rss-b" || hop.Port != "web" || len(inv.Nodes[0].Instances[0].Dials) != 1 {
		t.Fatalf("dials = %v, inventory %v; want the written one", got[digest], inv.Nodes[0].Instances[0].Dials)
	}
}

// TestDeriveDials_DeclaredDialLivesInTheModel: a dial the service declares
// and the instance does not write is derived into the model only.
func TestDeriveDials_DeclaredDialLivesInTheModel(t *testing.T) {
	inv := dialInventory()
	got, _ := deriveDials(testGraph(inv), map[string]confgen.Manifest{"digest": {Dials: map[string]confgen.DialDecl{"rss": rssDial}}})
	if hop := got["home/digest"]["rss"]; hop.Instance != "home/rss" || hop.Port != "web" {
		t.Fatalf("dials = %v, want home/rss:web", got["home/digest"])
	}
	if inv.Nodes[0].Instances[0].Dials != nil {
		t.Fatalf("inventory dials = %v, want none written", inv.Nodes[0].Instances[0].Dials)
	}
}
