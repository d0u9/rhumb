package validate

import (
	"github.com/d0u9/rhumb/derive"
	"maps"
	"net/netip"
	"slices"
)

func (c *checkContext) checkScopeAllowLists() {
	_, fanOut := c.fanOut()
	for _, id := range fanOut {
		for _, rule := range c.model.ProxyDownstreams(id) {
			c.checkScopeAllowList(rule)
		}
	}
}

func (c *checkContext) checkScopeAllowList(edge derive.ProxyDownstream) {
	written, ok := c.model.ProxyOptions(edge.To)["remote_ip_allow"]
	if !ok {
		return
	}
	expected := map[string]bool{}
	complete := true
	for _, scope := range edge.Scopes {
		if len(scope.Subnets) == 0 {
			complete = false
		}
		for _, subnet := range scope.Subnets {
			expected[scopeCIDR(subnet)] = true
		}
	}
	actual, valid := scopeAllowList(written)
	if !valid || !maps.Equal(actual, expected) || !complete && len(actual) != 0 {
		c.add("route %q: %s:%s proxy.remote_ip_allow does not match ingress scopes (subnets %v)",
			edge.Route, edge.To.Instance, edge.To.Port, slices.Sorted(maps.Keys(expected)))
	}
}

func scopeAllowList(value any) (map[string]bool, bool) {
	out := map[string]bool{}
	switch list := value.(type) {
	case []string:
		for _, entry := range list {
			out[scopeCIDR(entry)] = true
		}
	case []any:
		for _, entry := range list {
			text, ok := entry.(string)
			if !ok {
				return nil, false
			}
			out[scopeCIDR(text)] = true
		}
	default:
		return nil, false
	}
	return out, true
}

func scopeCIDR(value string) string {
	if prefix, err := netip.ParsePrefix(value); err == nil {
		return prefix.Masked().String()
	}
	return value
}
