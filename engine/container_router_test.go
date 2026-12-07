package engine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/internal/testfixture"
	"github.com/d0u9/rhumb/validate"
)

func editRouterNode(t *testing.T, root, old, next string) {
	t.Helper()
	path := filepath.Join(root, "nodes/node-a.yaml")
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), old) {
		t.Fatalf("fixture has no %q", old)
	}
	testfixture.WriteFile(t, path, strings.Replace(string(body), old, next, 1))
}

func TestContainerRouterInNodeContext(t *testing.T) {
	const withRouter = `[{"gateway":"10.0.5.1","name":"edge","router":{"address":"10.0.5.10","id":"router-01"},"subnet":"10.0.5.0/24"},{"name":"other","subnet":"10.0.6.0/24"}]`
	const withoutRouter = `[{"gateway":"10.0.5.1","name":"edge","subnet":"10.0.5.0/24"},{"name":"other","subnet":"10.0.6.0/24"}]`
	for _, tc := range []struct {
		name string
		want string
	}{
		{"declared", withRouter},
		{"omitted", withoutRouter},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := testfixture.RouterRoot(t)
			if tc.name == "omitted" {
				editRouterNode(t, root, ", router: router-01", "")
			}
			l, err := engine.Load(root)
			if err != nil {
				t.Fatal(err)
			}
			if err := engine.RefuseInvalid(l); err != nil {
				t.Fatal(err)
			}
			r := engine.Renderer{Data: l, RootPath: root}
			files, err := r.RenderTarget("node-a/listener")
			if err != nil {
				t.Fatal(err)
			}
			if len(files) != 1 || strings.TrimSpace(string(files[0].Bytes)) != tc.want {
				t.Fatalf("rendered %v, want %s", files, tc.want)
			}
		})
	}
}

func TestContainerRouterValidation(t *testing.T) {
	for _, tc := range []struct{ name, old, next, want string }{
		{"unknown", "router: router-01", "router: missing", `router "missing" names no instance on node "node-a"`},
		{"another node", "router: router-01", "router: remote-router", `router "remote-router" names no instance on node "node-a"`},
		{"qualified reference", "router: router-01", "router: node-b/remote-router", `router "node-b/remote-router" must use an instance id local to node "node-a"`},
		{"not joined", "{edge: 10.0.5.10}", "{other: 10.0.6.10}", `router "router-01" does not join this container network`},
		{"dynamic address", "{edge: 10.0.5.10}", "{edge: null}", `router "router-01" must have a fixed address`},
		{"host runtime", "  - id: router-01\n", "  - id: router-01\n    runtime: host\n", `router "router-01" does not join this container network`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := testfixture.RouterRoot(t)
			testfixture.WriteFile(t, filepath.Join(root, "nodes/node-b.yaml"), `id: node-b
instances:
  - {id: remote-router, service: example}
`)
			editRouterNode(t, root, tc.old, tc.next)
			l, err := engine.Load(root)
			if err != nil {
				t.Fatal(err)
			}
			want := `node "node-a": container network "edge": ` + tc.want
			found := false
			for _, issue := range validate.Check(engine.CheckInput(l)) {
				if strings.Contains(issue.Message, want) {
					found = true
				}
			}
			if !found {
				t.Errorf("missing validation issue %q", want)
			}
			if router, ok := l.Resolved.ContainerRouter("node-a", "edge"); ok {
				t.Errorf("invalid router was resolved: %+v", router)
			}
		})
	}
}

func TestRenderRejectsInvalidRouterAddressWhenReadingNode(t *testing.T) {
	for _, invalid := range []string{"10.0.6.10", "10.0.5.1", "invalid"} {
		root := testfixture.RouterRoot(t)
		editRouterNode(t, root, "edge: 10.0.5.10", "edge: "+invalid)
		l, err := engine.Load(root)
		if err != nil {
			t.Fatal(err)
		}
		r := engine.Renderer{Data: l, RootPath: root}
		if _, err := r.RenderTarget("node-a/listener"); err == nil || !strings.Contains(err.Error(), "router") {
			t.Errorf("address %q: render error = %v, want router problem", invalid, err)
		}
	}
}

func TestNodeNetworkMetadata(t *testing.T) {
	root := testfixture.RouterRoot(t)
	testfixture.WriteFile(t, filepath.Join(root, "networks.yaml"), "networks: [{name: internet}, {name: lan, subnet: 10.0.0.0/24, gateway: 10.0.0.1}]\nuniversal: internet\n")
	testfixture.WriteFile(t, filepath.Join(root, "hosts.yaml"), "hosts: {host-a: {endpoints: {internet: {address: 203.0.113.10}, lan: {address: 10.0.0.2}}}}\n")
	testfixture.WriteFile(t, filepath.Join(root, "services/example/config.tmpl"), "{{ toJSON (node).networks }}")
	l, err := engine.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	r := engine.Renderer{Data: l, RootPath: root}
	files, err := r.RenderTarget("node-a/listener")
	const want = `{"internet":{"address":"203.0.113.10"},"lan":{"address":"10.0.0.2","gateway":"10.0.0.1","subnet":"10.0.0.0/24"}}`
	if err != nil || len(files) != 1 || string(files[0].Bytes) != want {
		t.Fatalf("rendered %v, err = %v, want %s", files, err, want)
	}
}

func TestNodeNetworkMetadataRejectsInvalidSubnet(t *testing.T) {
	root := testfixture.RouterRoot(t)
	testfixture.WriteFile(t, filepath.Join(root, "networks.yaml"), "networks: [{name: internet, subnet: invalid}]\nuniversal: internet\n")
	testfixture.WriteFile(t, filepath.Join(root, "services/example/config.tmpl"), "{{ toJSON (node).networks }}")
	l, err := engine.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	r := engine.Renderer{Data: l, RootPath: root}
	if _, err := r.RenderTarget("node-a/listener"); err == nil || !strings.Contains(err.Error(), "not a CIDR prefix") {
		t.Fatalf("render error = %v", err)
	}
}
