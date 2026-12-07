package inventory

import (
	"reflect"
	"testing"
)

// Standalone leaves out bound hosts and keeps devices; NetworksOf reads a
// device's interfaces as it reads a host's, with the host's endpoints and
// reaches.
func TestStandaloneAndNetworksOf(t *testing.T) {
	r := &Root{
		Nodes: []Node{{ID: "node-1", Host: "host-a"}},
		Hosts: map[string]Host{
			"host-a": {},
			"host-b": {Reaches: []string{"lab"}, Endpoints: map[string]Endpoint{"internet": {Address: "198.51.100.1"}},
				Attachment: Attachment{Interfaces: map[string]Interface{"en": {Addresses: map[string]InterfaceAddress{"v4": {Network: "home"}}}}}},
		},
		Devices: map[string]Device{"sw-1": {Attachment: Attachment{Interfaces: map[string]Interface{"en": {Addresses: map[string]InterfaceAddress{"v4": {Network: "home"}}}}}}},
	}
	var keys []string
	for _, a := range r.Standalone() {
		keys = append(keys, a.Key)
	}
	if !reflect.DeepEqual(keys, []string{"host-b", "sw-1"}) {
		t.Fatalf("standalone = %v", keys)
	}
	if got := r.NetworksOf("host-b"); !reflect.DeepEqual(got, []string{"home", "internet", "lab"}) {
		t.Fatalf("host networks = %v", got)
	}
	if got := r.NetworksOf("sw-1"); !reflect.DeepEqual(got, []string{"home"}) {
		t.Fatalf("device networks = %v", got)
	}
}
