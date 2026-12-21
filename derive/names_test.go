package derive

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/inventory"
)

// layeredDNSInventory is host-a on two networks: its primary interface en
// on home, en2 on lab, each the endpoint there.
func layeredDNSInventory() *inventory.Root {
	ref := func(iface string) inventory.AddressRef { return inventory.AddressRef{Interface: iface, Address: "v4"} }
	home, lab := ref("en"), ref("en2")
	inv := &inventory.Root{
		Networks: []string{"home", "lab"},
		Naming:   inventory.Naming{Domain: "example.com", Zones: map[string]inventory.Zone{"dev": {}}, Interfaces: []string{"en", "en2", "wifi"}},
		Hosts: map[string]inventory.Host{"host-a": {
			Alias: "host-a", Zone: "dev", Attachment: inventory.Attachment{Primary: "en",
				Interfaces: map[string]inventory.Interface{
					"en":  {MAC: "02:00:00:00:00:11", Addresses: map[string]inventory.InterfaceAddress{"v4": {Network: "home", IP: "10.0.0.10"}}},
					"en2": {MAC: "02:00:00:00:00:12", Addresses: map[string]inventory.InterfaceAddress{"v4": {Network: "lab", IP: "10.1.0.10"}}},
				}},
			Endpoints: map[string]inventory.Endpoint{"home": {From: &home}, "lab": {From: &lab}},
		}},
		Nodes: []inventory.Node{{ID: "node-a", Host: "host-a", Instances: []inventory.Instance{{ID: "service-a", Service: "web", Ports: map[string]inventory.Port{"web": {Names: []string{"server.example.com"}}}}}}},
		Names: map[string]string{"nas.example.com": "host-a.dev.example.com", "files.example.com": "nas.example.com"},
	}
	inv = inv.Normalized()
	return inv
}

func dnsRecords(t *testing.T, inv *inventory.Root) map[string][]Name {
	t.Helper()
	tables, issues := Empty(testGraph(inv), nil).Names()
	if len(issues) > 0 {
		t.Fatalf("Names: %v", issues)
	}
	return tables
}
func dnsValues(records []Name) map[string]string {
	out := map[string]string{}
	for _, r := range records {
		out[r.Name] = r.Type + " " + r.Value
	}
	return out
}

// The primary interface carries the host's own name; every interface its
// own; a published name follows the endpoint's interface.
func TestNamesLayeredNetworksAndFlatten(t *testing.T) {
	tables := dnsRecords(t, layeredDNSInventory())
	wants := map[string]map[string]string{
		"home": {"host-a-en.dev.example.com": "A 10.0.0.10", "host-a.dev.example.com": "A 10.0.0.10", "server.example.com": "CNAME host-a.dev.example.com",
			"nas.example.com": "CNAME host-a.dev.example.com", "files.example.com": "CNAME nas.example.com"},
		"lab": {"host-a-en2.dev.example.com": "A 10.1.0.10", "server.example.com": "CNAME host-a-en2.dev.example.com"},
	}
	for network, want := range wants {
		if got := dnsValues(tables[network]); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v, want %v", network, got, want)
		}
		flat, issues := FlattenNames(tables[network])
		if len(issues) > 0 || len(flat) != len(want) {
			t.Fatalf("flatten %s: %v %v", network, flat, issues)
		}
	}
}

// Moving an endpoint to another interface moves only what follows it.
func TestNamesEndpointSwitch(t *testing.T) {
	inv := layeredDNSInventory()
	h := inv.Hosts["host-a"]
	h.Interfaces["wifi"] = inventory.Interface{Addresses: map[string]inventory.InterfaceAddress{"v4": {Network: "home", IP: "10.0.0.11"}}}
	before := dnsRecords(t, inv)
	ref := inventory.AddressRef{Interface: "wifi", Address: "v4"}
	h.Endpoints["home"] = inventory.Endpoint{From: &ref}
	inv = inv.Normalized()
	after := dnsRecords(t, inv)
	if !reflect.DeepEqual(before["lab"], after["lab"]) {
		t.Fatal("switch changed lab records")
	}
	old, new := dnsValues(before["home"]), dnsValues(after["home"])
	old["server.example.com"] = "CNAME host-a-wifi.dev.example.com"
	if !reflect.DeepEqual(old, new) {
		t.Fatalf("switch changed other names: %v -> %v", old, new)
	}
}

// An interface with an IPv4 and an IPv6 address on one network publishes
// its one name as both, and a CNAME to it flattens to both.
func TestNamesDualStackInterface(t *testing.T) {
	inv := layeredDNSInventory()
	inv.Hosts["host-a"].Interfaces["en"].Addresses["v6"] = inventory.InterfaceAddress{Network: "home", IP: "2001:db8::10"}
	home := dnsRecords(t, inv)["home"]
	var got []string
	for _, n := range home {
		if n.Name == "host-a.dev.example.com" || n.Name == "host-a-en.dev.example.com" {
			got = append(got, n.Name+" "+n.Type+" "+n.Value)
		}
	}
	want := []string{"host-a-en.dev.example.com A 10.0.0.10", "host-a-en.dev.example.com AAAA 2001:db8::10",
		"host-a.dev.example.com A 10.0.0.10", "host-a.dev.example.com AAAA 2001:db8::10"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("records = %v, want %v", got, want)
	}
	flat, issues := FlattenNames(home)
	var server []string
	for _, n := range flat {
		if n.Name == "server.example.com" {
			server = append(server, n.Type+" "+n.Value)
		}
	}
	if len(issues) > 0 || !reflect.DeepEqual(server, []string{"A 10.0.0.10", "AAAA 2001:db8::10"}) {
		t.Fatalf("flattened server = %v %v", server, issues)
	}
}

func TestNamesProxyUsesFrontHostDevice(t *testing.T) {
	inv := layeredDNSInventory()
	inv.Nodes = append(inv.Nodes, inventory.Node{ID: "backend", Networks: inventory.Networks{"home": "10.0.0.20"}, Instances: []inventory.Instance{{ID: "backend-web", Service: "web", Ports: map[string]inventory.Port{"web": {Names: []string{"backend.example.com"}}}}}})
	inv.Routes = map[string]inventory.Route{"proxy": {Hops: []string{"service-a:web", "backend-web:web"}}}
	tables, issues := Empty(testGraph(inv), map[string]confgen.Manifest{"web": {Downstreams: confgen.DownstreamsMany}}).Names()
	if len(issues) > 0 {
		t.Fatal(issues)
	}
	for network, device := range map[string]string{"home": "host-a.dev.example.com", "lab": "host-a-en2.dev.example.com"} {
		if got := dnsValues(tables[network])["backend.example.com"]; got != "CNAME "+device {
			t.Errorf("%s proxy DNS = %s", network, got)
		}
	}
}

func TestNamesRejectInvalidLayers(t *testing.T) {
	tests := []struct {
		name, issue string
		change      func(*inventory.Root)
	}{
		{"two IPv4 addresses on one interface", "duplicate name", func(inv *inventory.Root) {
			inv.Hosts["host-a"].Interfaces["en"].Addresses["extra"] = inventory.InterfaceAddress{Network: "home", IP: "10.0.0.12"}
		}},
		{"duplicate published name", "duplicate name", func(inv *inventory.Root) {
			p := inv.Nodes[0].Instances[0].Ports["web"]
			p.Published = p.Names[0]
			p.Names = append(p.Names, p.Published)
			inv.Nodes[0].Instances[0].Ports["web"] = p
		}},
		{"absent alias", "absent", func(inv *inventory.Root) { inv.Names["missing.example.com"] = "absent.example.com" }},
		{"published alias collision", "name", func(inv *inventory.Root) { inv.Names["server.example.com"] = "host-a.dev.example.com" }},
		{"device alias collision", "name", func(inv *inventory.Root) { inv.Names["host-a.dev.example.com"] = "host-a-en.dev.example.com" }},
		{"interface alias collision", "name", func(inv *inventory.Root) { inv.Names["host-a-en.dev.example.com"] = "host-a.dev.example.com" }},
		{"orphan cycle", "cycle", func(inv *inventory.Root) {
			inv.Names["x.example.com"] = "y.example.com"
			inv.Names["y.example.com"] = "x.example.com"
		}},
		{"case trailing dot collision", "name", func(inv *inventory.Root) { inv.Names["HOST-A.DEV.EXAMPLE.COM."] = "host-a-en.dev.example.com" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inv := layeredDNSInventory()
			tt.change(inv)
			_, issues := Empty(testGraph(inv), nil).Names()
			if !strings.Contains(strings.Join(issues, "\n"), tt.issue) {
				t.Fatalf("issues=%v, want %q", issues, tt.issue)
			}
		})
	}
}

func TestFlattenNamesRejectsIncompleteAndCyclicGraphs(t *testing.T) {
	for _, tt := range []struct {
		name, issue string
		records     []Name
	}{
		{"missing same network target", "absent", []Name{{Name: "a.example.com", Type: "CNAME", Value: "elsewhere.example.com"}}},
		{"cycle", "cycle", []Name{{Name: "a.example.com", Type: "CNAME", Value: "b.example.com"}, {Name: "b.example.com", Type: "CNAME", Value: "a.example.com"}}},
		{"canonical collision", "duplicate", []Name{{Name: "A.example.com.", Type: "A", Value: "10.0.0.10"}, {Name: "a.example.com", Type: "CNAME", Value: "A.example.com."}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out, issues := FlattenNames(tt.records)
			if out != nil || !strings.Contains(strings.Join(issues, "\n"), tt.issue) {
				t.Fatalf("flatten=%v %v", out, issues)
			}
		})
	}
}

func TestNamesCNAMEHopLimit(t *testing.T) {
	for _, hops := range []int{8, 9} {
		t.Run(fmt.Sprint(hops), func(t *testing.T) {
			records := []Name{{Name: "end.example.com", Type: "A", Value: "10.0.0.10"}}
			target := "end.example.com"
			for i := 0; i < hops; i++ {
				name := fmt.Sprintf("alias-%d.example.com", i)
				records = append(records, Name{Name: name, Type: "CNAME", Value: target})
				target = name
			}
			out, issues := FlattenNames(records)
			if hops == 8 && (len(issues) > 0 || len(out) != len(records)) {
				t.Fatalf("eight hops rejected: %v", issues)
			}
			if hops == 9 && (out != nil || !strings.Contains(strings.Join(issues, "\n"), "exceeds 8")) {
				t.Fatalf("nine hops accepted: %v %v", out, issues)
			}
		})
	}
}

func TestNamesIPFallbackAndDomainEndpoint(t *testing.T) {
	inv := layeredDNSInventory()
	h := inv.Hosts["host-a"]
	h.Alias, h.Zone, h.Primary = "", "", ""
	h.Endpoints["lab"] = inventory.Endpoint{Address: "host-a.example.net"}
	inv.Hosts["host-a"] = h
	inv.Names = nil
	inv = inv.Normalized()
	tables := dnsRecords(t, inv)
	if got := dnsValues(tables["home"])["server.example.com"]; got != "A 10.0.0.10" {
		t.Fatalf("fallback: %s", got)
	}
	if got := dnsValues(tables["lab"])["server.example.com"]; got != "CNAME host-a.example.net" {
		t.Fatalf("domain endpoint CNAME: %s", got)
	}
	if _, issues := FlattenNames(tables["home"]); len(issues) > 0 {
		t.Fatal(issues)
	}
}

// A container on a network is one more member of it: named in the container
// zone, and reserved at the address its runtime assigns.
func TestContainerOnANetwork(t *testing.T) {
	inv := layeredDNSInventory()
	inv.Nodes[0].Instances = append(inv.Nodes[0].Instances, inventory.Instance{ID: "node-a/hub-01", Path: "nodes/node-a.yaml", Service: "web",
		Networks: map[string]inventory.NetworkJoin{"home": {IP: "10.0.0.21", MAC: "02:00:00:00:00:21"}}})
	if got := dnsValues(dnsRecords(t, inv)["home"]); got["hub-01.dev.example.com"] != "" {
		t.Fatalf("named without a container zone: %v", got)
	}
	inv.Naming.ContainerZone = "dev"
	tables := dnsRecords(t, inv)
	if got := dnsValues(tables["home"])["hub-01.dev.example.com"]; got != "A 10.0.0.21" {
		t.Fatalf("home names it %q", got)
	}
	if got := dnsValues(tables["lab"])["hub-01.dev.example.com"]; got != "" {
		t.Fatalf("lab names it %q", got)
	}
	want := []Reservation{{ID: "node-a/hub-01", Address: "10.0.0.21", MAC: "02:00:00:00:00:21"}}
	if got := Empty(testGraph(inv), nil).Reservations("home"); !reflect.DeepEqual(got, want) {
		t.Fatalf("reservations = %+v, want %+v", got, want)
	}
}
