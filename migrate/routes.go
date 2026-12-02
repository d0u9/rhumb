package migrate

import (
	"fmt"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

func renameMigrationRoutes(inv *inventory.Root, changes []Rename) (map[string][]string, []resolve.Change, error) {
	refs := map[string][]string{}
	if len(changes) == 0 {
		return refs, nil, nil
	}
	byName := map[string]string{}
	destinations := map[string]bool{}
	for _, change := range changes {
		if _, ok := inv.Routes[change.From]; !ok {
			return nil, nil, fmt.Errorf("route %q does not exist", change.From)
		}
		if _, ok := inv.Routes[change.To]; ok {
			return nil, nil, fmt.Errorf("route %q already exists", change.To)
		}
		if destinations[change.To] {
			return nil, nil, fmt.Errorf("route destination %q given more than once", change.To)
		}
		destinations[change.To] = true
		byName[change.From] = change.To
		refs[change.From] = append(refs[change.From], inventory.RoutesFilename+": "+inventory.YAMLKey("routesFile.Routes")+"."+change.From)
	}
	renamed := resolve.Rename(inv, resolve.TargetRouteOrSet, byName)
	for _, c := range renamed {
		if c.Where != "" {
			refs[c.Old] = append(refs[c.Old], c.Where)
		}
	}
	for from, to := range byName {
		route := inv.Routes[from]
		route.Scope, _ = inventory.RouteScope(to)
		delete(inv.Routes, from)
		inv.Routes[to] = route
	}
	for from := range refs {
		slices.Sort(refs[from])
	}
	return refs, renamed, nil
}

// Target resolves a plain new route name within the source route's scope.
func (c Rename) Target() string {
	if !strings.Contains(c.To, inventory.QualifiedSep) {
		if scope, _ := inventory.RouteScope(c.From); scope != "" {
			return inventory.QualifiedID(scope, c.To)
		}
	}
	return c.To
}
