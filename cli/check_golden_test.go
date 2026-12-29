package cli

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/internal/golden"
	"github.com/d0u9/rhumb/internal/testfixture"
)

var updateCheck = flag.Bool("update-check", false, "rewrite check golden files")

const checkNode = "id: host-a\ndirs: {container: /srv/docker}\ninstances:\n  - id: app\n    service: example-app\n"
const checkService = "auth: none\ntemplate: app.tmpl\ndefaults: document\noutput: app.txt\n"

func TestCheckGolden(t *testing.T) {
	expected := map[string][]byte{}
	for name, source := range golden.Roots(t) {
		root := golden.FakeRoot(t, source)
		store := t.TempDir()
		// Check reports a fatal load error itself, so a broken root
		// does not need an initialized secret store.
		_ = writeImplied(t, root, store)
		expected[name+".golden"] = checkGolden(t, root, store)
	}
	for _, tc := range []struct{ name, file, body string }{
		{"broken-users", "users.yaml", "["},
		{"broken-routes", "routes.yaml", "["},
		{"broken-links", "links.yaml", "["},
		{"broken-networks", "networks.yaml", "["},
		{"broken-hosts", "hosts.yaml", "["},
		{"broken-names", "names.yaml", "["},
		{"routed-broken-hosts", "hosts.yaml", "["},
		{"routed-broken-networks", "networks.yaml", "["},
		{"routed-broken-names", "names.yaml", "["},
		{"broken-node", "nodes/host-a.yaml", "["},
		{"broken-service", "services/example-app/confgen.yaml", "["},
		{"old-docker", "services/example-app/docker.yaml", "defaults: {image: example:1}\n"},
		{"broken-deploy", "services/example-app/deploy.yaml", "["},
		{"broken-export", "services/example-app/exports/share/confgen.yaml", "["},
		{"broken-partial", "services/example-app/partials/shared.tmpl", `{{ define "unused" }}{{ end }}`},
		{"wrong-deploy-key", "nodes/host-a.yaml", checkNode + "    runtime: docker\n    deploy: {unknown-key: true}\n"},
		{"no-role", "services/example-app/confgen.yaml", "auth: none\n"},
		{"secret-missing", "services/example-app/confgen.yaml", checkService + "self: {example-token: {kind: opaque}}\n"},
		{"secret-orphaned", "", ""},
		{"certificate-unreadable", "services/example-app/confgen.yaml", checkService + "self: {tls: {kind: certificate}}\n"},
	} {
		root, store := t.TempDir(), t.TempDir()
		testfixture.WriteFile(t, filepath.Join(root, "nodes/host-a.yaml"), checkNode)
		testfixture.WriteFile(t, filepath.Join(root, "services/example-app/confgen.yaml"), checkService)
		testfixture.WriteFile(t, filepath.Join(root, "services/example-app/app.tmpl"), "app\n")
		if tc.name == "broken-export" {
			testfixture.WriteFile(t, filepath.Join(root, "networks.yaml"), "networks: [{name: internet}]\nuniversal: internet\n")
			testfixture.WriteFile(t, filepath.Join(root, "hosts.yaml"), "hosts: {host-a: {endpoints: {internet: {address: 203.0.113.10}}}}\n")
			testfixture.WriteFile(t, filepath.Join(root, "nodes/host-a.yaml"), strings.Replace(checkNode, "instances:", "host: host-a\ninstances:", 1)+"    ports: {main: 443}\n")
			testfixture.WriteFile(t, filepath.Join(root, "routes.yaml"), "routes: {app: {hops: [host-a/app:main]}}\n")
			testfixture.WriteFile(t, filepath.Join(root, "users.yaml"), "users: {alice: {devices: none, access: [app], export: share}}\n")
		}
		if strings.HasPrefix(tc.name, "routed-") {
			// A route between two nodes needs an address from hosts.yaml
			// on a network from networks.yaml: with either table broken,
			// deriving it would fail, so the parse failure is all check
			// reports.
			for _, id := range []string{"host-a", "host-b"} {
				testfixture.WriteFile(t, filepath.Join(root, "nodes", id+".yaml"), strings.Replace(checkNode, "host-a", id+"\nhost: "+id, 1)+"    ports: {main: 443}\n")
			}
			testfixture.WriteFile(t, filepath.Join(root, "networks.yaml"), "networks: [{name: lan}]\n")
			testfixture.WriteFile(t, filepath.Join(root, "hosts.yaml"), "hosts:\n  host-a: {endpoints: {lan: {address: 192.0.2.10}}}\n  host-b: {endpoints: {lan: {address: 192.0.2.20}}}\n")
			testfixture.WriteFile(t, filepath.Join(root, "routes.yaml"), "routes: {app: {hops: [host-b/app:main, host-a/app:main]}}\n")
		}
		if tc.name == "wrong-deploy-key" {
			testfixture.WriteFile(t, filepath.Join(root, "services/example-app/deploy.yaml"), "container: {defaults: {image: example:1}}\n")
		}
		if tc.name == "secret-orphaned" {
			writeSecret(t, store, "host-a/app/self/example-token", "invented-value")
		}
		if tc.name == "certificate-unreadable" {
			writeSecret(t, store, "host-a/app/self/tls/key", "invented-value")
			writeSecret(t, store, "host-a/app/self/tls/cert", "invented-value")
		}
		if tc.file != "" {
			testfixture.WriteFile(t, filepath.Join(root, tc.file), tc.body)
		}
		expected[tc.name+".golden"] = checkGolden(t, root, store)
	}
	golden.CheckDir(t, filepath.Join("testdata", "check"), expected, *updateCheck)
}

func checkGolden(t *testing.T, root, store string) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := Call(nil, &out, io.Discard, []string{"check"}, nil, checkConfig(root, store)); err != nil {
		fmt.Fprintf(&out, "error: %v\n", err)
	}
	return golden.NormalizeRoot(root, bytes.ReplaceAll(out.Bytes(), []byte(store), []byte("<secrets>")))
}
