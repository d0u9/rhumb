package migrate_test

import (
	"io"
	"slices"
	"testing"

	"github.com/d0u9/rhumb/cli"
	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/internal/testfixture"
	"github.com/d0u9/rhumb/resolve"
)

func TestMigrateRouteScopeAndPublishedReferences(t *testing.T) {
	routes := "routes:\n  site:\n    hops: [node-a/proxy-01:https]\n    name: site.example.test\n    also: [lan, edge]\n  lan:\n    home:\n      hops: [node-a/proxy-01:https]\n      name: home.example.test\n"
	root := testfixture.RouteScopesRoot(t, routes, "")
	values := cli.Values{
		"node": {"from=node-a,to=node-a"}, "apply": {"true"}, "yes": {"true"},
		"network":   {"from=lan,to=private", "from=edge,to=bridge"},
		"published": {"instance=proxy-01,port=https,from=home.example.test,to=renamed.example.test"},
		"route":     {"from=lan/home,to=house"},
	}
	settings := cli.Settings{Root: root, Secrets: t.TempDir()}
	for range 2 {
		if err := cli.Call(nil, io.Discard, io.Discard, []string{"migrate", "node"}, values, settings); err != nil {
			t.Fatal(err)
		}
	}
	loaded, err := engine.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := scopeNames(loaded.Resolved.RouteSourceScopes("site")); !slices.Equal(got, []string{"", "private", "bridge"}) {
		t.Fatalf("scopes after reload = %v", got)
	}
	if got := scopeNames(loaded.Resolved.RouteSourceScopes("private/house")); !slices.Equal(got, []string{"private"}) {
		t.Fatalf("primary scope after reload = %v", got)
	}
	if got := loaded.Resolved.RouteName("private/house"); got != "renamed.example.test" {
		t.Fatalf("selected name after reload = %q", got)
	}
	if err := engine.RefuseInvalid(loaded); err != nil {
		t.Fatal(err)
	}
}

func scopeNames(scopes []resolve.Scope) []string {
	var names []string
	for _, scope := range scopes {
		names = append(names, scope.Name)
	}
	return names
}
