package validate

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

// TestExampleInventoryLoadsDerivesAndValidates checks that the worked
// inventory loads, derives and validates without diagnostics.
func TestExampleInventoryLoadsDerivesAndValidates(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("no caller information")
	}
	root := filepath.Join(filepath.Dir(file), "..", "examples", "conf")
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("examples/conf: %v", err)
	}

	inv, err := inventory.Load(root)
	if err != nil {
		t.Fatalf("inventory.Load: %v", err)
	}
	for _, problem := range inv.Problems {
		t.Error(problem.Message)
	}
	if len(inv.Nodes) == 0 {
		t.Fatal("no nodes found")
	}

	confRoot, err := confgen.Load(root)
	if err != nil {
		t.Fatalf("confgen.Load: %v", err)
	}
	for _, problem := range confRoot.Problems {
		t.Error(problem.Message)
	}
	exportDefs := map[string]confgen.Export{}
	for _, def := range confRoot.Exports {
		exportDefs[def.Name] = def.Export
	}
	manifests := map[string]confgen.Manifest{}
	for _, svc := range confRoot.Services {
		manifests[svc.Name] = svc.Manifest
	}
	if len(manifests) == 0 {
		t.Fatal("no services found")
	}

	graph := resolve.Resolve(inv)
	model, err := derive.Derive(graph, manifests)
	if err != nil {
		t.Fatalf("derive.Derive: %v", err)
	}
	if len(slices.Collect(model.ExportInstances())) == 0 {
		t.Fatal("nothing derived — the example's routes and access grant nothing")
	}

	issues := validateInventory(inv, manifests, exportDefs, model, nil)
	for _, issue := range issues {
		t.Errorf("validate: %s", issue.Message)
	}
}
