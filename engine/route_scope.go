package engine

import (
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

func renderScopes(source []resolve.Scope) []map[string]any {
	var scopes []map[string]any
	for _, scope := range source {
		scopes = append(scopes, renderScope(scope))
	}
	return scopes
}

func (m Renderer) entryPublished(instance string, ports inventory.Ports) map[string][]map[string]any {
	out := map[string][]map[string]any{}
	for port := range ports {
		for _, entry := range m.Data.Derived.Entrances(instance, port) {
			if entry.Name != "" {
				scopes := renderScopes(m.Data.Derived.PublishedScopes(instance, port, entry.Name))
				out[port] = append(out[port], map[string]any{"name": entry.Name, "scopes": scopes})
			}
		}
	}
	return out
}

func renderScope(scope resolve.Scope) map[string]any {
	return map[string]any{"name": scope.Name, "subnets": scope.Subnets}
}
