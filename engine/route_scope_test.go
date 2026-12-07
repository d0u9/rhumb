package engine_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/internal/testfixture"
	"github.com/d0u9/rhumb/resolve"
)

func TestRouteScopesRenderAndPublish(t *testing.T) {
	root := testfixture.RouteScopesRoot(t, testfixture.ScopedRoutes, "")
	loaded, err := engine.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.RefuseInvalid(loaded); err != nil {
		t.Fatal(err)
	}
	mapping := loaded.Derived.Mappings("node-a/proxy-01")["https"]
	addresses := slices.Clone(mapping.Addresses)
	slices.Sort(addresses)
	if !slices.Equal(addresses, []string{"127.0.0.1", "192.0.2.10"}) {
		t.Fatalf("published addresses = %v", addresses)
	}
	renderer := engine.Renderer{Data: loaded, RootPath: root}
	files, err := renderer.RenderTarget("node-a/proxy-01")
	if err != nil {
		t.Fatal(err)
	}
	want := `site.example.test=[{"name":"lan","subnets":["192.0.2.0/24"]},{"name":"edge","subnets":["10.0.5.0/24"]},{"name":"node-a","subnets":["127.0.0.0/8","::1/128"]}]
{"https":[{"name":"site.example.test","scopes":[{"name":"lan","subnets":["192.0.2.0/24"]},{"name":"edge","subnets":["10.0.5.0/24"]},{"name":"node-a","subnets":["127.0.0.0/8","::1/128"]}]},{"name":"home.example.test","scopes":[{"name":"lan","subnets":["192.0.2.0/24"]},{"name":"edge","subnets":["10.0.5.0/24"]}]},{"name":"unused.example.test","scopes":null}]}
home.example.test=10.0.5.10
site.example.test=10.0.5.10
`
	if len(files) != 1 || string(files[0].Bytes) != want {
		t.Fatalf("rendered = %v; want %s", files, want)
	}
}

func TestRouteScopeValidation(t *testing.T) {
	for _, tc := range []struct{ old, next, options, want string }{
		{"edge, node-a", "missing, node-a", "", `scoped to "missing"`},
		{"edge, node-a", "spare, node-a", "", "which has no address there"},
		{"name: site.example.test", "name: missing.example.test", "", "is not published by entry"},
		{"", "", ", proxy: {remote_ip_allow: [192.0.2.0/24]}", "proxy.remote_ip_allow does not match"},
		{"", "", ", proxy: {remote_ip_allow: ['::1/128', 10.0.5.0/24, 192.0.2.0/24, 127.0.0.0/8]}", ""},
	} {
		t.Run(tc.next+tc.options, func(t *testing.T) {
			root := testfixture.RouteScopesRoot(t, strings.Replace(testfixture.ScopedRoutes, tc.old, tc.next, 1), tc.options)
			loaded, err := engine.Load(root)
			if err == nil {
				err = engine.RefuseInvalid(loaded)
			}
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("check = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestContainerDNSIsEmptyWhenNoRouteEnters(t *testing.T) {
	routes := strings.ReplaceAll(testfixture.ScopedRoutes, "also: [edge", "also: [lan")
	root := testfixture.RouteScopesRoot(t, routes, "")
	testfixture.WriteFile(t, filepath.Join(root, "services/example-proxy/config.tmpl"),
		`{{ len (names "edge") }}/{{ len (flatnames "edge") }}`)
	loaded, err := engine.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	files, err := (engine.Renderer{Data: loaded, RootPath: root}).RenderTarget("node-a/proxy-01")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || string(files[0].Bytes) != "0/0" {
		t.Fatalf("rendered = %v; want empty bridge name tables", files)
	}
}

func TestRouteScopeRejectsConflictingProxyRules(t *testing.T) {
	for _, tc := range []struct{ file, suffix, routes, want string }{
		{"nodes/node-a.yaml", "  - id: alt-01\n    service: example-site\n    ports: {web: 8081}\n",
			testfixture.ScopedRoutes + "    alt:\n      hops: [node-a/proxy-01:https, node-a/alt-01:web]\n      name: site.example.test\n      also: [edge]\n",
			"with overlapping ingress scopes"},
		{"services/example-site/confgen.yaml", "proxy: {remote_ip_allow: [192.0.2.0/24]}\n",
			testfixture.ScopedRoutes, "proxy.remote_ip_allow does not match"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			root := testfixture.RouteScopesRoot(t, tc.routes, "")
			path := filepath.Join(root, tc.file)
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			testfixture.WriteFile(t, path, string(raw)+tc.suffix)
			loaded, err := engine.Load(root)
			if err == nil {
				err = engine.RefuseInvalid(loaded)
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("check = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestSelectedRouteNameReachesBackend(t *testing.T) {
	root := testfixture.RouteScopesRoot(t, testfixture.ScopedRoutes, ", published: old.example.test")
	testfixture.WriteFile(t, filepath.Join(root, "services/example-site/site.tmpl"), `{{ published "web" }}`)
	loaded, err := engine.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	files, err := (engine.Renderer{Data: loaded, RootPath: root}).RenderTarget("node-a/site-01")
	if err != nil {
		t.Fatal(err)
	}
	if string(files[0].Bytes) != "site.example.test" {
		t.Fatalf("backend rendered %s", files[0].Bytes)
	}
}

func TestBridgeScopePreservesUnscopedHostPublication(t *testing.T) {
	root := testfixture.RouteScopesRoot(t, "routes: {home: {hops: [node-a/proxy-01:https], also: [edge]}}\n", "")
	path := filepath.Join(root, "nodes/node-a.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	testfixture.WriteFile(t, path, strings.Replace(string(raw), "host: host-a\n", "", 1))
	loaded, err := engine.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	got := loaded.Derived.Mappings("node-a/proxy-01")["https"].Addresses
	if !slices.Equal(got, []string{"0.0.0.0"}) {
		t.Fatalf("publish addresses = %v", got)
	}
}

func TestUnnamedProxyRoutesKeepOnlyTheirBackendNames(t *testing.T) {
	routes := strings.Replace(testfixture.ScopedRoutes, "      name: site.example.test\n", "", 1)
	routes += "    other:\n      hops: [node-a/proxy-01:https, node-a/other-01:web]\n      also: [edge]\n"
	root := testfixture.RouteScopesRoot(t, routes, ", published: [blog.example.test, alias.example.test]")
	node := filepath.Join(root, "nodes/node-a.yaml")
	raw, err := os.ReadFile(node)
	if err != nil {
		t.Fatal(err)
	}
	testfixture.WriteFile(t, node, string(raw)+"  - id: other-01\n    service: example-site\n    ports: {web: {port: 8081, published: other.example.test}}\n")
	testfixture.WriteFile(t, filepath.Join(root, "services/example-proxy/config.tmpl"),
		`{{ range downstreams }}{{ .Published }} {{ join " " .Aliases }}
{{ end }}{{ range flatnames "edge" }}{{ .Name }} {{ end }}`)
	loaded, err := engine.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.RefuseInvalid(loaded); err != nil {
		t.Fatal(err)
	}
	files, err := (engine.Renderer{Data: loaded, RootPath: root}).RenderTarget("node-a/proxy-01")
	if err != nil {
		t.Fatal(err)
	}
	if got := string(files[0].Bytes); got != "other.example.test \nblog.example.test alias.example.test\nalias.example.test blog.example.test home.example.test other.example.test " {
		t.Fatalf("rendered = %q", got)
	}
}

func TestRepeatedExplicitSiteSharesForwardingRule(t *testing.T) {
	routes := strings.Replace(testfixture.ScopedRoutes, "      also: [edge, node-a]", "      also: [edge]", 1) +
		"  node-a:\n    local:\n      hops: [node-a/proxy-01:https, node-a/site-01:web]\n      name: site.example.test\n"
	root := testfixture.RouteScopesRoot(t, routes, ", proxy: {remote_ip_allow: [192.0.2.0/24, 10.0.5.0/24, 127.0.0.0/8, '::1/128']}")
	loaded, err := engine.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.RefuseInvalid(loaded); err != nil {
		t.Fatal(err)
	}
	rules := loaded.Derived.ProxyDownstreams("node-a/proxy-01")
	if len(rules) != 1 || len(rules[0].Scopes) != 3 {
		t.Fatalf("forwarding rules = %+v", rules)
	}
}

// A client of a route reaches its entry at the name the route selects, the
// name the proxy dispatches on and DNS answers, not the port's first name.
func TestClientUsesTheRouteSelectedName(t *testing.T) {
	root := testfixture.RouteScopesRoot(t, testfixture.ScopedRoutes, "")
	loaded, err := engine.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	proxy := resolve.Hop{Instance: "node-a/proxy-01", Port: "https"}
	site := resolve.Hop{Instance: "node-a/site-01", Port: "web"}
	for _, tc := range []struct {
		route string
		hop   resolve.Hop
		want  string
	}{
		{"lan/home", proxy, "home.example.test"},
		{"lan/site", site, "site.example.test"},
		{"", proxy, "site.example.test"},
	} {
		if got := loaded.Derived.RouteNameAt(tc.route, tc.hop); got != tc.want {
			t.Errorf("RouteNameAt(%q, %v) = %q, want %q", tc.route, tc.hop, got, tc.want)
		}
	}
	if got := loaded.Derived.PublishedOn("lan/home", proxy, "internet"); got != "home.example.test" {
		t.Errorf("PublishedOn = %q, want the selected name", got)
	}
}
