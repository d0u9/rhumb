package engine

import (
	"reflect"
	"testing"

	"github.com/d0u9/rhumb/internal/golden"
	"github.com/d0u9/rhumb/inventory"
)

// TestLoadLeavesTheInventoryAuthored: deriving writes nothing into the
// inventory, so what engine.Load returns equals what was read.
func TestLoadLeavesTheInventoryAuthored(t *testing.T) {
	for name, root := range golden.Roots(t) {
		read, err := inventory.Load(root)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		// A root built to fail derivation still returns what it loaded.
		loaded, _ := Load(root)
		if !reflect.DeepEqual(read, loaded.Inv) {
			t.Errorf("%s: loading the engine changed the inventory", name)
		}
	}
}
