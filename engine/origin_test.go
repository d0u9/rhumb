package engine

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/internal/golden"
	"github.com/d0u9/rhumb/secretstore"
)

const originRoot = "../derive/testdata/route-origin"
const monitorOrigin = "host-a/monitor-01"
const monitorCredential = "host-b/gate-01/web/host-a/monitor-01/default"

func TestRouteOriginRender(t *testing.T) {
	r, secrets := originRenderer(t, originRoot)
	golden.CheckDir(t, "testdata/route-origin", map[string][]byte{
		"monitor.golden": identityArtefact(t, r, monitorOrigin),
		"gate.golden":    identityArtefact(t, r, "host-b/gate-01"),
	}, *updateRender)

	root := copyOriginRoot(t)
	callerRoutes, err := os.ReadFile("../derive/testdata/caller-identity/routes.yaml")
	if err != nil {
		t.Fatal(err)
	}
	writeOriginFile(t, root, "routes.yaml", string(callerRoutes))
	after, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	r.Data, r.RootPath = after, root
	for _, id := range []string{monitorOrigin, "host-b/gate-01"} {
		if out := string(identityArtefact(t, r, id)); strings.Contains(out, "host-a/monitor-01") || strings.Contains(out, "synthetic-monitor-token") {
			t.Errorf("revoked credential still renders in %s", id)
		}
	}
	paths := ImpliedSecrets(after.Derived)
	for _, p := range paths {
		if filepath.ToSlash(p.String()) == monitorCredential {
			t.Fatal("revoked credential is still implied")
		}
	}
	result, err := secretstore.Sync(secrets, paths)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Orphaned) != 1 || filepath.ToSlash(result.Orphaned[0].String()) != monitorCredential {
		t.Fatalf("orphaned paths = %v, want %s", result.Orphaned, monitorCredential)
	}
}

func TestRouteOriginSelectsNamedUpstream(t *testing.T) {
	root := copyOriginRoot(t)
	routes, err := os.ReadFile(filepath.Join(root, "routes.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	writeOriginFile(t, root, "routes.yaml", string(routes)+
		"  web-monitor:\n    hops: [host-a/monitor-01, host-b/proxy-01:https, host-b/web-01:web]\n")
	r, _ := originRenderer(t, root)
	if _, err := r.RenderTarget(monitorOrigin); err == nil || !strings.Contains(err.Error(), "push-monitor, web-monitor") {
		t.Fatalf("ambiguous upstream error = %v", err)
	}

	const path = "services/example-monitor/monitor.tmpl"
	for _, tc := range []struct{ route, want string }{
		{"push-monitor", "push-monitor host-a-monitor-01 synthetic-monitor-token"},
		{"web-monitor", "web-monitor "},
	} {
		writeOriginFile(t, root, path, `{{ with upstream "`+tc.route+`" }}{{ .Route }} {{ if .Account }}{{ .Account }} {{ .Secret }}{{ end }}{{ end }}`)
		reload(t, &r)
		if got := string(identityArtefact(t, r, monitorOrigin)); got != tc.want {
			t.Errorf("route %s = %q, want %q", tc.route, got, tc.want)
		}
	}
	writeOriginFile(t, root, path, `{{ upstream "missing" }}`)
	reload(t, &r)
	if _, err := r.RenderTarget(monitorOrigin); err == nil || !strings.Contains(err.Error(), `route "missing" is not available`) {
		t.Fatalf("unknown upstream error = %v", err)
	}
}

func originRenderer(t *testing.T, root string) (Renderer, string) {
	t.Helper()
	r, secrets := identityRenderer(t, root)
	writeOriginFile(t, secrets, monitorCredential, "synthetic-monitor-token")
	paths := ImpliedSecrets(r.Data.Derived)
	if !slices.ContainsFunc(paths, func(p secretstore.Path) bool { return filepath.ToSlash(p.String()) == monitorCredential }) {
		t.Fatal("missing implied monitor credential")
	}
	return r, secrets
}

func copyOriginRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(originRoot)); err != nil {
		t.Fatal(err)
	}
	return root
}

func writeOriginFile(t *testing.T, root, name, content string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// An origin that also listens on a hop of another route keeps that route's
// upstream: it is one of the routes the program uses, not dropped because
// the instance starts a route elsewhere.
func TestRouteOriginKeepsListeningUpstream(t *testing.T) {
	root := copyOriginRoot(t)
	writeOriginFile(t, root, "nodes/host-a.yaml",
		"id: host-a\nhost: host-a\ninstances:\n  - id: monitor-01\n    service: example-monitor\n    ports: {api: 9000}\n")
	routes, err := os.ReadFile(filepath.Join(root, "routes.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	writeOriginFile(t, root, "routes.yaml", string(routes)+
		"  local:\n    hops: [host-a/monitor-01:api, host-b/proxy-01:https, host-b/web-01:web]\n")
	r, _ := originRenderer(t, root)
	if _, err := r.RenderTarget(monitorOrigin); err == nil || !strings.Contains(err.Error(), "local, push-monitor") {
		t.Fatalf("upstream error = %v, want both routes named", err)
	}
}

func TestProcessOriginKeepsEveryUpstream(t *testing.T) {
	root := copyOriginRoot(t)
	routes, err := os.ReadFile(filepath.Join(root, "routes.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	writeOriginFile(t, root, "routes.yaml", string(routes)+
		"  web-monitor:\n    hops: [host-a/monitor-01, host-b/proxy-01:https, host-b/web-01:web]\n")
	writeOriginFile(t, root, "services/example-monitor/monitor.tmpl", `{{ toJSON upstreams }}`)
	r, _ := originRenderer(t, root)
	want := string(identityArtefact(t, r, monitorOrigin))
	for _, route := range []string{"push-monitor", "web-monitor"} {
		if !strings.Contains(want, `"Route":"`+route+`"`) {
			t.Fatalf("standalone monitor is missing %s: %s", route, want)
		}
	}

	writeOriginFile(t, root, "nodes/host-a.yaml", `id: host-a
host: host-a
processes:
  bundle-01:
    service: example-bundle
instances:
  - id: monitor-01
    service: example-monitor
    process: bundle-01
`)
	writeOriginFile(t, root, "services/example-bundle/confgen.yaml",
		"auth: none\ntemplate: bundle.tmpl\ndefaults: document\noutput: bundle.txt\n")
	writeOriginFile(t, root, "services/example-bundle/bundle.tmpl",
		`{{ range members }}{{ toJSON .Upstreams }}{{ end }}`)
	r.Data, err = Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(identityArtefact(t, r, "host-a/bundle-01")); got != want {
		t.Fatalf("process member upstreams = %s, want %s", got, want)
	}
}

// A program scraping many machines tells them apart by the node each route ends
// on, not by the proxy or relay in front.
func TestRouteOriginNamesTheNodeItEndsOn(t *testing.T) {
	root := copyOriginRoot(t)
	writeOriginFile(t, root, "nodes/host-c.yaml", `id: host-c
host: host-c
instances:
  - id: gate-02
    service: example-gate
    ports: {web: 8092}
`)
	hosts, err := os.ReadFile(filepath.Join(root, "hosts.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	writeOriginFile(t, root, "hosts.yaml", string(hosts)+"  host-c: {endpoints: {internet: {address: 192.0.2.30}}}\n")
	routes, err := os.ReadFile(filepath.Join(root, "routes.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	writeOriginFile(t, root, "routes.yaml", string(routes)+
		"  gate-direct:\n    hops: [host-a/monitor-01, host-c/gate-02:web]\n"+
		"  gate-proxied:\n    hops: [host-a/monitor-01, host-b/proxy-01:https, host-c/gate-02:web]\n")
	l, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	reaches, err := Renderer{Data: l, RootPath: root}.UpstreamsFor(monitorOrigin, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, reach := range reaches {
		got[reach.Route] = reach.Node + " " + reach.Service
	}
	want := map[string]string{
		"push-monitor": "host-b example-gate", "gate-direct": "host-c example-gate", "gate-proxied": "host-c example-gate",
	}
	if !maps.Equal(got, want) {
		t.Errorf("routes end on %v, want %v", got, want)
	}
}
