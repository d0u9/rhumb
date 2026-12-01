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

// TestDerivedFactsVariantDerivesBoth keeps the guard above meaningful: one
// golden root writes neither a principal nor a dial its model derives.
func TestDerivedFactsVariantDerivesBoth(t *testing.T) {
	loaded, err := Load(golden.Roots(t)["reverse-exit-derived-facts"])
	if err != nil {
		t.Fatal(err)
	}
	if user, ok := loaded.Derived.Principal("home/client-home"); !ok || user != "alice" {
		t.Errorf("principal = %q, %v; want alice derived", user, ok)
	}
	if hop := loaded.Derived.Dials("home/client-home")["exit"]; hop.Instance != "home/ss-home" || hop.Port != "users" {
		t.Errorf("exit dial = %+v; want home/ss-home:users derived", hop)
	}
}
