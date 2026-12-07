package engine

import (
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/render"
	"github.com/d0u9/rhumb/resolve"
)

// renderScopes is the render form of route scopes, in their order.
func renderScopes(source []resolve.Scope) []render.Scope {
	var scopes []render.Scope
	for _, scope := range source {
		scopes = append(scopes, render.Scope{Name: scope.Name, Subnets: scope.Subnets})
	}
	return scopes
}

// publishedWithScopes is every name each port is reached at, with the
// scopes of the routes reaching it there.
func (m Renderer) publishedWithScopes(instance string, ports inventory.Ports) map[string][]render.PublishedName {
	out := map[string][]render.PublishedName{}
	for port := range ports {
		for _, name := range m.Data.Derived.PublicNames(instance, port) {
			scopes := renderScopes(m.Data.Derived.PublishedScopes(instance, port, name))
			out[port] = append(out[port], render.PublishedName{Name: name, Scopes: scopes})
		}
	}
	return out
}
