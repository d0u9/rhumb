package resolve

import (
	"testing"

	"github.com/d0u9/rhumb/inventory"
)

func TestRenameZone(t *testing.T) {
	source := &inventory.Root{
		Naming: inventory.Naming{Zones: map[string]inventory.Zone{"dev": {Domain: new("example.test")}}, DeviceZone: "dev"},
		Hosts:  map[string]inventory.Host{"host-a": {Alias: "host-a", Zone: "dev"}},
	}
	inv := source.Clone()
	changes, err := RenameZone(inv, "dev", "lab")
	if err != nil || len(changes) != 2 {
		t.Fatalf("changes: %v, %v", changes, err)
	}
	if inv.Naming.DeviceZone != "lab" || inv.Hosts["host-a"].Zone != "lab" || source.Hosts["host-a"].Zone != "dev" {
		t.Fatal("wrong zone references")
	}
	if _, exists := inv.Naming.Zones["dev"]; exists {
		t.Fatal("old zone remains")
	}
	h := inv.Hosts["host-a"]
	h.Endpoints = map[string]inventory.Endpoint{"internet": {Self: new(true)}}
	if name, err := h.EndpointAddress("internet", inv.Naming); name != "host-a.lab.example.test" || err != nil {
		t.Fatalf("self: %q, %v", name, err)
	}
}
