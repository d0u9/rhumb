package validate

import (
	"maps"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/inventory"
)

// Names are computed from what naming declares, so each part a name is
// built from must be declared and be a DNS label.
func TestHostIssuesNaming(t *testing.T) {
	naming := inventory.Naming{Domain: "example.com", Zones: map[string]inventory.Zone{"dev": {}, "idev": {}}, DeviceZone: "idev", Interfaces: []string{"en", "wl"}}
	lan := map[string]inventory.Interface{"en": {Addresses: map[string]inventory.InterfaceAddress{"v4": {Network: "home", IP: "10.0.0.10"}}}}
	named := inventory.Host{Alias: "alpha", Zone: "dev", Primary: "en", Interfaces: lan}
	tests := []struct {
		name string
		edit func(*inventory.Root)
		want string
	}{
		{"valid", func(*inventory.Root) {}, ""},
		{"undeclared zone", func(r *inventory.Root) { h := r.Hosts["host-a"]; h.Zone = "lab"; r.Hosts["host-a"] = h }, "not one of naming.zones"},
		{"device zone undeclared", func(r *inventory.Root) { r.Naming.Zones = map[string]inventory.Zone{"dev": {}} }, "device_zone \"idev\" is not one of zones"},
		{"alias not a label", func(r *inventory.Root) { h := r.Hosts["host-a"]; h.Alias = "a.b"; r.Hosts["host-a"] = h }, "not a DNS label"},
		{"primary missing", func(r *inventory.Root) { h := r.Hosts["host-a"]; h.Primary = "wl"; r.Hosts["host-a"] = h }, "names no interface"},
		{"zone without alias", func(r *inventory.Root) { h := r.Hosts["host-a"]; h.Alias = ""; r.Hosts["host-a"] = h }, "only with an alias"},
		{"undeclared interface key", func(r *inventory.Root) {
			r.Hosts["host-a"].Interfaces["eth9"] = inventory.Interface{}
		}, "not one of naming.interfaces"},
		{"no domain", func(r *inventory.Root) { r.Naming.Domain = "" }, "declares no domain"},
		{"device shares a host key", func(r *inventory.Root) { r.Devices["host-a"] = inventory.Device{} }, "has the key of hosts.yaml: hosts.host-a"},
		{"device without zone", func(r *inventory.Root) { r.Naming.DeviceZone = "" }, `zone "" is not one of naming.zones`},
		{"device key not a label", func(r *inventory.Root) { r.Devices["switch_1"] = inventory.Device{} }, "not a DNS label"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			host := named
			host.Interfaces = maps.Clone(lan)
			inv := &inventory.Root{Networks: []string{"home"}, Naming: naming,
				Hosts:   map[string]inventory.Host{"host-a": host},
				Devices: map[string]inventory.Device{"switch-1": {Attachment: inventory.Attachment{Primary: "en", Interfaces: map[string]inventory.Interface{"en": {}}}}}}
			tt.edit(inv)
			got := strings.Join(namingIssues(inv), "\n")
			if tt.want == "" && got != "" || !strings.Contains(got, tt.want) {
				t.Fatalf("issues = %q, want %q", got, tt.want)
			}
		})
	}
}

// Identifiers follow the patterns naming declares, and a node's ID names
// the directory its file sits in.
func TestHostIssuesNamePatterns(t *testing.T) {
	match := inventory.NamePatterns{Nodes: `(?P<group>[a-z]+)-[a-z0-9]+`, Hosts: `host-[a-z]`, Devices: `sw-[0-9]+`}
	tests := []struct {
		name  string
		edit  func(*inventory.Root)
		wants []string
	}{
		{"valid", func(*inventory.Root) {}, nil},
		{"node off pattern", func(r *inventory.Root) { r.Nodes[0].ID = "Alice_phone" }, []string{`node "Alice_phone" does not match`}},
		{"node in another group", func(r *inventory.Root) { r.Nodes[0].Group = "bob" }, []string{`is in directory "bob", and its ID names group "alice"`}},
		{"host off pattern", func(r *inventory.Root) { r.Hosts["server-1"] = inventory.Host{} }, []string{`"server-1" does not match`}},
		{"device off pattern", func(r *inventory.Root) { r.Devices["switch"] = inventory.Device{} }, []string{`"switch" does not match`}},
		{"pattern does not compile", func(r *inventory.Root) { r.Naming.Match.Hosts = "(" }, []string{"naming.yaml: match.hosts", "missing closing )"}},
		{"pattern is whole", func(r *inventory.Root) { r.Hosts["xhost-ax"] = inventory.Host{} }, []string{`"xhost-ax" does not match`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inv := &inventory.Root{Naming: inventory.Naming{Match: match},
				Nodes:   []inventory.Node{{ID: "alice-phone", Group: "alice"}},
				Hosts:   map[string]inventory.Host{"host-a": {}},
				Devices: map[string]inventory.Device{"sw-1": {}}}
			tt.edit(inv)
			got := strings.Join(namingIssues(inv), "\n")
			if tt.wants == nil && strings.Contains(got, "match") {
				t.Fatalf("issues = %q", got)
			}
			for _, want := range tt.wants {
				if !strings.Contains(got, want) {
					t.Fatalf("issues = %q, want %q", got, want)
				}
			}
		})
	}
}
