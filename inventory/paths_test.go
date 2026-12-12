package inventory

import "testing"

func TestMovedProgramPath(t *testing.T) {
	for _, c := range []struct{ path, want string }{
		{"nodes/a/host-a.yaml", "nodes/b/host-b.yaml"},
		{"nodes/a/apps/web.yaml", "nodes/b/apps/web.yaml"},
		{"", ""},
	} {
		if got := MovedProgramPath(c.path, "nodes/a/host-a.yaml", "nodes/b/host-b.yaml"); got != c.want {
			t.Errorf("MovedProgramPath(%q) = %q, want %q", c.path, got, c.want)
		}
	}
	if got := MovedProgramPath("nodes/a/apps/web.yaml", "nodes/a/host-a.yaml", "nodes/a/host-b.yaml"); got != "nodes/a/apps/web.yaml" {
		t.Errorf("same directory moved the instance file to %q", got)
	}
}

func TestEndpointSource(t *testing.T) {
	self := true
	for want, e := range map[string]Endpoint{
		"self":             {Self: &self},
		"lan/v4":           {From: &AddressRef{Interface: "lan", Address: "v4"}},
		"host.example.net": {Address: "host.example.net"},
	} {
		if got := e.Source(); got != want {
			t.Errorf("Source = %q, want %q", got, want)
		}
	}
}
