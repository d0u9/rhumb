package cli

import (
	"bytes"
	"flag"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/internal/golden"
	"github.com/d0u9/rhumb/internal/testfixture"
)

var updateCheck = flag.Bool("update-check", false, "rewrite check golden files")

const checkNode = "id: host-a\ninstances:\n  - id: app\n    service: example-app\n"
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
		{"broken-node", "nodes/host-a.yaml", "["},
		{"broken-service", "services/example-app/confgen.yaml", "["},
		{"broken-deploy", "services/example-app/deploy/confgen.yaml", "["},
		{"broken-docker", "services/example-app/docker.yaml", "["},
		{"broken-export", "services/example-app/exports/share/confgen.yaml", "["},
		{"wrong-deploy-key", "nodes/host-a.yaml", checkNode + "    runtime: docker\n    deploy: {unknown-key: true}\n"},
		{"no-role", "services/example-app/confgen.yaml", "auth: none\n"},
		{"secret-missing", "services/example-app/confgen.yaml", checkService + "self: {example-token: {kind: opaque}}\n"},
		{"secret-orphaned", "", ""},
	} {
		root, store := t.TempDir(), t.TempDir()
		testfixture.WriteFile(t, filepath.Join(root, "nodes/host-a.yaml"), checkNode)
		testfixture.WriteFile(t, filepath.Join(root, "services/example-app/confgen.yaml"), checkService)
		if tc.name == "broken-export" {
			testfixture.WriteFile(t, filepath.Join(root, "networks.yaml"), "networks: [{name: internet}]\nuniversal: internet\n")
			testfixture.WriteFile(t, filepath.Join(root, "hosts.yaml"), "hosts: {host-a: {endpoints: {internet: {address: 203.0.113.10}}}}\n")
			testfixture.WriteFile(t, filepath.Join(root, "nodes/host-a.yaml"), strings.Replace(checkNode, "instances:", "host: host-a\ninstances:", 1)+"    ports: {main: 443}\n")
			testfixture.WriteFile(t, filepath.Join(root, "routes.yaml"), "routes: {app: {hops: [host-a/app:main]}}\n")
			testfixture.WriteFile(t, filepath.Join(root, "users.yaml"), "users: {alice: {devices: none, access: [app], export: share}}\n")
		}
		if tc.name == "wrong-deploy-key" {
			testfixture.WriteFile(t, filepath.Join(root, "services/example-app/docker.yaml"), "defaults: {image: example:1}\n")
		}
		if tc.name == "secret-orphaned" {
			writeSecret(t, store, "host-a/app/self/example-token", "invented-value")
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
	if err := Check(nil, &out, nil, nil, checkConfig(root, store)); err != nil {
		fmt.Fprintf(&out, "error: %v\n", err)
	}
	output := golden.NormalizeRoot(root, bytes.ReplaceAll(out.Bytes(), []byte(store), []byte("<secrets>")))
	// Check iterates a map when reporting services without a role. Keep
	// the diagnostic block in place and compare its entries in name order.
	lines := strings.Split(string(output), "\n")
	isNoRole := func(line string) bool {
		return strings.HasPrefix(line, "service ") && strings.HasSuffix(line, ": no role declared")
	}
	start := slices.IndexFunc(lines, isNoRole)
	if start >= 0 {
		end := start
		for end < len(lines) && isNoRole(lines[end]) {
			end++
		}
		slices.Sort(lines[start:end])
	}
	return []byte(strings.Join(lines, "\n"))
}
