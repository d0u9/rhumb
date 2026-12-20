package migrate_test

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/cli"
	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/internal/testfixture"
)

func TestMigrationRenamesContainerRouter(t *testing.T) {
	for _, tc := range []struct{ node, rename, want string }{
		{"node-a", "from=router-01,to=router-02", "router-02"},
		{"node-b", "from=router-01,to=router-02", "router-02"},
		{"node-b", "", "router-01"},
	} {
		t.Run(tc.node+"/"+tc.want, func(t *testing.T) {
			root := testfixture.RouterRoot(t)
			values := cli.Values{
				"apply": {"true"}, "yes": {"true"}, "node": {"from=node-a,to=" + tc.node},
			}
			if tc.rename != "" {
				values["instance"] = []string{tc.rename}
			}
			err := cli.Call(nil, io.Discard, io.Discard, []string{"migrate", "node"}, values, cli.Settings{Root: root, Secrets: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(root, "nodes", tc.node+".yaml"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(data), "router: "+tc.want) {
				t.Errorf("node file did not write the local router id %q", tc.want)
			}
			l, err := engine.Load(root)
			if err != nil {
				t.Fatal(err)
			}
			if router, ok := l.Resolved.ContainerRouter(tc.node, "edge"); !ok || router.ID != tc.want || router.Address != "10.0.5.10" {
				t.Errorf("router after reread = %+v, found %t", router, ok)
			}
		})
	}
}

func TestMigrationRouterYAMLForms(t *testing.T) {
	for _, tc := range []struct{ name, network, old, next string }{
		{"merged", "  - &bridge {name: edge, subnet: 10.0.5.0/24, router: router-01}\n  - {<<: *bridge, name: other, subnet: 10.0.6.0/24}", "router-01", "router-02"},
		{"YAML null spelling", "  - {name: edge, subnet: 10.0.5.0/24, router: router-01}", "router-01", "null"},
		{"tagged scalar", "  - {name: edge, subnet: 10.0.5.0/24, router: !!int 123}", "123", "router-02"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := testfixture.RouterRoot(t)
			node := filepath.Join(root, "nodes/node-a.yaml")
			body := "id: node-a\nhost: host-a\nruntime: docker\ncontainers:\n" + tc.network + "\ninstances:\n  - id: " + strconv.Quote(tc.old) + "\n    service: example\n    containers: {edge: 10.0.5.10"
			if tc.name == "merged" {
				body += ", other: 10.0.6.10"
			}
			testfixture.WriteFile(t, node, body+"}\n")
			settings := cli.Settings{Root: root, Secrets: t.TempDir()}
			values := cli.Values{"node": {"from=node-a,to=node-a"}, "instance": {"from=" + tc.old + ",to=" + tc.next}}
			if err := cli.Call(nil, io.Discard, io.Discard, []string{"migrate", "node"}, values, settings); err != nil {
				t.Fatalf("preview: %v", err)
			}
			values["apply"], values["yes"] = []string{"true"}, []string{"true"}
			if err := cli.Call(nil, io.Discard, io.Discard, []string{"migrate", "node"}, values, settings); err != nil {
				t.Fatalf("apply: %v", err)
			}
			l, err := engine.Load(root)
			if err != nil {
				t.Fatal(err)
			}
			for _, c := range l.Inv.Nodes[0].Containers {
				if router, ok := l.Resolved.ContainerRouter("node-a", c.Name); !ok || router.ID != tc.next {
					t.Errorf("router of %s = %+v, found %t", c.Name, router, ok)
				}
			}
		})
	}
}

func TestMigrationRouterReportKeepsOpaqueReferences(t *testing.T) {
	root := testfixture.RouterRoot(t)
	node := filepath.Join(root, "nodes/node-a.yaml")
	data, err := os.ReadFile(node)
	if err != nil {
		t.Fatal(err)
	}
	testfixture.WriteFile(t, node, string(data)+"    values: {router: router-01}\n")
	var report bytes.Buffer
	values := cli.Values{"node": {"from=node-a,to=node-b"}, "instance": {"from=router-01,to=router-02"}}
	if err := cli.Call(nil, &report, io.Discard, []string{"migrate", "node"}, values, cli.Settings{Root: root, Secrets: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	text := report.String()
	for _, want := range []string{"containers[0].router", "values: {router: router-01}"} {
		if !strings.Contains(text, want) {
			t.Errorf("report is missing %q", want)
		}
	}
	if strings.Contains(text, "gateway: 10.0.5.1, router: router-01") {
		t.Error("typed router reference also appears in manual review")
	}
}
