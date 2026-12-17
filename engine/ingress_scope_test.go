package engine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/internal/testfixture"
)

func TestSharedIngressRechecksLocalScopes(t *testing.T) {
	root := testfixture.RouteScopesRoot(t, `routes:
  lan:
    main:
      name: site.example.test
      hops: [node-a/proxy-01:https, node-a/site-01:web]
  edge:
    alt:
      name: site.example.test
      hops: [node-a/proxy-01:https, node-a/site-02:web]
`, "")
	f := filepath.Join(root, "nodes/node-a.yaml")
	raw, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	testfixture.WriteFile(t, f, strings.Replace(string(raw), "service: example-proxy", "service: example-proxy\n    active_ingress: node-b/proxy-02", 1)+"  - {id: site-02, service: example-site, ports: {web: 8081}}\n")
	testfixture.WriteFile(t, filepath.Join(root, "hosts.yaml"), `hosts:
  host-a: {endpoints: {internet: {address: 203.0.113.10}, lan: {address: 192.0.2.10}}}
  host-b: {endpoints: {internet: {address: 203.0.113.11}, lan: {address: 192.0.2.11}}}
`)
	testfixture.WriteFile(t, filepath.Join(root, "nodes/node-b.yaml"), `id: node-b
host: host-b
runtime: docker
containers: [{name: edge, subnet: 192.0.2.128/25}]
instances:
  - id: proxy-02
    service: example-proxy
    ingress_source: node-a/proxy-01
    containers: {edge: 192.0.2.130}
    ports: {https: 443}
  - {id: main, service: example-site, backend_for: node-a/site-01, ports: {web: 8080}}
  - {id: alt, service: example-site, backend_for: node-a/site-02, ports: {web: 8081}}
`)
	l, e := engine.Load(root)
	if e != nil {
		t.Fatal(e)
	}
	if err := engine.RefuseInvalid(l); err == nil || !strings.Contains(err.Error(), "overlapping ingress scopes") {
		t.Fatalf("unexpected check: %v", err)
	}
}
