package derive

import (
	"reflect"
	"testing"

	"github.com/d0u9/rhumb/inventory"
)

func TestHostDerivedNetworkValues(t *testing.T) {
	inst := inventory.Instance{ID: "node-1/service", Service: "example", Ports: inventory.Ports{"main": {Names: []string{"service.home.test"}}}}
	inv := &inventory.Root{Networks: []string{"home"}, Nodes: []inventory.Node{{ID: "node-1", Host: "host-a", Instances: []inventory.Instance{inst}}}, Hosts: map[string]inventory.Host{"host-a": {
		Attachment: inventory.Attachment{Interfaces: map[string]inventory.Interface{"wired": {MAC: "02:00:00:00:00:11", Addresses: map[string]inventory.InterfaceAddress{"primary": {Network: "home", IP: "10.0.0.10", DHCPReservation: true}}}}},
		Endpoints:  map[string]inventory.Endpoint{"home": {From: &inventory.AddressRef{Interface: "wired", Address: "primary"}}},
	}}}
	inv = inv.Normalized()
	tables, conflicts := Empty(testGraph(inv), nil).Names()
	if len(conflicts) != 0 || len(tables["home"]) != 1 || tables["home"][0].Value != "10.0.0.10" {
		t.Fatalf("DNS: %v %v", tables, conflicts)
	}
	rows := reservations(inv, "home")
	if len(rows) != 1 || rows[0].ID != "host-a/wired/primary" {
		t.Fatalf("reservation: %v", rows)
	}
	caller := inventory.Node{ID: "caller", Reaches: []string{"home"}}
	address, network, err := programAddress(inv, inventory.Program{}, caller, inst.Program, inv.Nodes[0])
	if err != nil || address != "10.0.0.10" || network != "home" {
		t.Fatalf("dial: %s %s %v", address, network, err)
	}
}

func TestHostEndpointSwitchPreservesAddressOwners(t *testing.T) {
	naming := inventory.Naming{Domain: "test", Zones: map[string]inventory.Zone{"home": {}}, Interfaces: []string{"wired", "wifi"}}
	inv := &inventory.Root{Naming: naming, Nodes: []inventory.Node{{ID: "node-1", Host: "host-a"}}, Hosts: map[string]inventory.Host{"host-a": {
		Alias: "host-a", Zone: "home", Attachment: inventory.Attachment{Primary: "wired",
			Interfaces: map[string]inventory.Interface{
				"wired": {MAC: "02:00:00:00:00:11", Addresses: map[string]inventory.InterfaceAddress{"a": {Network: "home", IP: "10.0.0.10", DHCPReservation: true}}},
				"wifi":  {MAC: "02:00:00:00:00:12", Addresses: map[string]inventory.InterfaceAddress{"a": {Network: "home", IP: "10.0.0.11", DHCPReservation: true}}},
			}}, Endpoints: map[string]inventory.Endpoint{"home": {From: &inventory.AddressRef{Interface: "wired", Address: "a"}}},
	}}}
	inv = inv.Normalized()
	before := reservations(inv, "home")
	if len(before) != 2 || before[0].ID != "host-a/wired/a" || before[1].ID != "host-a/wifi/a" {
		t.Fatalf("interface reservation labels = %+v", before)
	}
	tables, conflicts := Empty(testGraph(inv), nil).Names()
	if len(conflicts) != 0 || len(tables["home"]) != 3 {
		t.Fatalf("device names = %v %v", tables, conflicts)
	}
	h := inv.Hosts["host-a"]
	h.Endpoints["home"] = inventory.Endpoint{From: &inventory.AddressRef{Interface: "wifi", Address: "a"}}
	inv.Hosts["host-a"] = h
	inv = inv.Normalized()
	if inv.Nodes[0].Networks["home"] != "10.0.0.11" {
		t.Fatal("endpoint did not switch")
	}
	if after := reservations(inv, "home"); !reflect.DeepEqual(before, after) {
		t.Fatalf("switch changed reservations: %v / %v", before, after)
	}
	after, afterConflicts := Empty(testGraph(inv), nil).Names()
	if !reflect.DeepEqual(tables, after) || !reflect.DeepEqual(conflicts, afterConflicts) {
		t.Fatalf("switch changed device names: %v / %v", tables, after)
	}
}
