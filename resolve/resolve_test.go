package resolve

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/inventory"
)

func TestResolvePackageDependencies(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, dep := range strings.Fields(string(out)) {
		name, local := strings.CutPrefix(dep, "github.com/d0u9/rhumb/")
		if local && name != "resolve" && name != "inventory" {
			t.Errorf("resolve depends on %s", dep)
		}
	}
}

func TestResolveBrokenPolicy(t *testing.T) {
	inv := &inventory.Root{Nodes: []inventory.Node{
		{ID: "host-a", Broken: "example error", Instances: []inventory.Instance{
			{ID: "host-a/example-service", Service: "example-service"},
		}, Overrides: []inventory.Override{{ID: "host-a/example-override"}}},
	}}
	g := Resolve(inv)
	if _, _, ok := g.Instance("host-a/example-service", SkipBroken); ok {
		t.Fatal("SkipBroken found a broken instance")
	}
	if _, node, ok := g.Instance("host-a/example-service", IncludeBroken); !ok || node.Broken == "" {
		t.Fatal("IncludeBroken lost the broken authored instance")
	}
	if _, _, ok := g.Instance("host-a/example-override", IncludeBroken); ok {
		t.Fatal("Instance returned an override")
	}
	if _, _, ok := g.Override("host-a/example-override", IncludeBroken); !ok {
		t.Fatal("Override lost the broken override")
	}
}

func TestResolveKeepsValidationAndLoadDiagnostics(t *testing.T) {
	inv := &inventory.Root{
		Nodes: []inventory.Node{{ID: "host-a", Instances: []inventory.Instance{{
			ID: "host-a/example-service", Service: "example-service",
			Ports: inventory.PortsOf(map[string]int{"web": 8080}),
			Dials: map[string]string{"example-target": "host-b/example-missing:web"},
		}}}},
		Routes: map[string]inventory.Route{"example-route": {
			Hops: []string{"host-a/example-service:web", "host-a/example-service:missing"},
		}},
	}
	g := Resolve(inv)
	if got := g.EdgeError("example-route", 0); got == nil || got.Error() !=
		`derive: route "example-route": host-a/example-service has no port "missing"` {
		t.Fatalf("load error = %v", got)
	}
	report := g.RouteProblems()
	if len(report) != 2 || report[1].Message !=
		`route "example-route": hop "host-a/example-service:missing": instance "host-a/example-service" has no port "missing"` {
		t.Fatalf("route report = %+v", report)
	}
	if got := g.DialProblem("host-a/example-service", "example-target").Message; got !=
		`instance "host-a/example-service" dials "example-target" at instance "host-b/example-missing", which does not exist` {
		t.Fatalf("dial report = %q", got)
	}
}
