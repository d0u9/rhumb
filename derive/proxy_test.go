package derive

import (
	"testing"

	"github.com/d0u9/rhumb/resolve"
)

func TestScopesOverlap(t *testing.T) {
	loopback := []string{"127.0.0.0/8", "::1/128"}
	nodeA := resolve.Scope{Name: "node-a", Kind: resolve.NodeScope, Subnets: loopback}
	nodeB := resolve.Scope{Name: "node-b", Kind: resolve.NodeScope, Subnets: loopback}
	lan := resolve.Scope{Name: "lan", Kind: resolve.NetworkScope, Subnets: []string{"192.0.2.0/24"}}
	edge := resolve.Scope{Name: "edge", Kind: resolve.ContainerScope, Subnets: []string{"192.0.2.128/25"}}
	top := resolve.Scope{Kind: resolve.Unscoped}
	for _, tc := range []struct {
		a, b resolve.Scope
		want bool
	}{
		{nodeA, nodeA, true},
		{nodeA, nodeB, false},
		{nodeA, lan, false},
		{lan, edge, true},
		{top, nodeB, true},
	} {
		if got := scopesOverlap(tc.a, tc.b); got != tc.want {
			t.Errorf("scopesOverlap(%s, %s) = %t, want %t", tc.a.Name, tc.b.Name, got, tc.want)
		}
	}
}
