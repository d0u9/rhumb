package migrate

import (
	"slices"
	"testing"

	"github.com/d0u9/rhumb/inventory"
)

func TestHostEditsListsEditableFieldsOnly(t *testing.T) {
	self := true
	h := inventory.Host{
		Attachment: inventory.Attachment{Interfaces: map[string]inventory.Interface{
			"lan": {MAC: "02:00:00:00:00:01", Addresses: map[string]inventory.InterfaceAddress{"v4": {Network: "home", IP: "192.0.2.10"}}},
		}},
		Endpoints: map[string]inventory.Endpoint{
			"home":     {From: &inventory.AddressRef{Interface: "lan", Address: "v4"}},
			"internet": {Address: "host-a.example.test"},
			"vpn":      {Self: &self},
		},
	}
	var got []string
	for _, c := range HostEdits(h) {
		got = append(got, c.Kind+" "+c.From+" "+c.Source("host-a"))
		if c.From != c.To {
			t.Errorf("%s: From %q and To %q differ", c.Kind, c.From, c.To)
		}
	}
	want := []string{
		"mac 02:00:00:00:00:01 " + inventory.HostSource("host-a") + ".interfaces.lan.mac",
		"ip 192.0.2.10 " + inventory.AddressSource("host-a", "lan", "v4"),
		"target lan/v4 " + inventory.HostSource("host-a") + ".endpoints.home.from",
		"endpoint host-a.example.test " + inventory.HostSource("host-a") + ".endpoints.internet.address",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("HostEdits =\n%q\nwant\n%q", got, want)
	}
}
