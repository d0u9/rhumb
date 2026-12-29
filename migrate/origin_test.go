package migrate_test

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/cli"
	"github.com/d0u9/rhumb/internal/testfixture"
	"github.com/d0u9/rhumb/inventory"
)

func TestMigrationRenamesPortlessOrigin(t *testing.T) {
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../derive/testdata/route-origin")); err != nil {
		t.Fatal(err)
	}
	group := filepath.Join(root, "nodes", "example")
	if err := os.Mkdir(group, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, "nodes", "host-a.yaml"), filepath.Join(group, "host-a.yaml")); err != nil {
		t.Fatal(err)
	}
	secrets := t.TempDir()
	const gate = "host-b/gate-01/web"
	testfixture.WriteFile(t, filepath.Join(secrets, gate, "example/host-a/monitor-01", "default"), "synthetic-token")
	err := cli.Call(nil, io.Discard, io.Discard, []string{"migrate", "node"}, cli.Values{
		"apply": {"true"}, "yes": {"true"}, "node": {"from=host-a,to=host-a"},
		"instance": {"from=monitor-01,to=watch-01"},
	}, cli.Settings{Root: root, Secrets: secrets})
	if err != nil {
		t.Fatal(err)
	}
	for _, group := range []string{"example/host-a/monitor-01", "example/host-a/watch-01"} {
		data, err := os.ReadFile(filepath.Join(secrets, gate, group, "default"))
		if err != nil || string(data) != "synthetic-token" {
			t.Fatalf("missing credential for %s: %v", group, err)
		}
	}
	data, err := os.ReadFile(filepath.Join(root, "routes.yaml"))
	if err != nil || !strings.Contains(string(data), "[host-a/watch-01,") {
		t.Fatalf("routes.yaml = %s, err %v", data, err)
	}
	inv, err := inventory.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"host-a/watch-01", "host-b/proxy-01:https", "host-b/gate-01:web"}
	if got := inv.Routes["push-monitor"].Hops; !slices.Equal(got, want) {
		t.Fatalf("renamed hops = %q, want %q", got, want)
	}
}

// A dial's account is filed under the dialling instance, so renaming that
// instance moves the secret even though the port it sits at stays put. A
// dial its service declares with credential none holds no account, so the
// rename moves nothing and the old secret stays for --check to report.
func TestMigrationMovesDialCallerSecret(t *testing.T) {
	for _, credential := range []string{"", "none"} {
		t.Run("credential="+credential, func(t *testing.T) {
			root := t.TempDir()
			if err := os.CopyFS(root, os.DirFS("../derive/testdata/route-origin")); err != nil {
				t.Fatal(err)
			}
			manifest := "auth: none\ntemplate: pinger.tmpl\ndefaults: document\noutput: pinger.txt\n"
			if credential != "" {
				manifest += "dials:\n  gate: {service: example-gate, port: web, credential: " + credential + "}\n"
			}
			testfixture.WriteFile(t, filepath.Join(root, "services", "example-pinger", "confgen.yaml"), manifest)
			testfixture.WriteFile(t, filepath.Join(root, "services", "example-pinger", "pinger.tmpl"), "pinger")
			nodeFile := filepath.Join(root, "nodes", "host-b.yaml")
			node, err := os.ReadFile(nodeFile)
			if err != nil {
				t.Fatal(err)
			}
			testfixture.WriteFile(t, nodeFile, string(node)+`  - id: pinger-01
    service: example-pinger
    dials: {gate: gate-01:web}
`)
			secrets := t.TempDir()
			const gate = "host-b/gate-01/web"
			old := filepath.Join(secrets, gate, "host-b/pinger-01", "default")
			testfixture.WriteFile(t, old, "synthetic-pinger")
			err = cli.Call(nil, io.Discard, io.Discard, []string{"migrate", "node"}, cli.Values{
				"apply": {"true"}, "yes": {"true"}, "node": {"from=host-b,to=host-b"},
				"instance": {"from=pinger-01,to=ping-01"},
			}, cli.Settings{Root: root, Secrets: secrets})
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(secrets, gate, "host-b/ping-01", "default"))
			if moved := err == nil && string(data) == "synthetic-pinger"; moved != (credential == "") {
				t.Fatalf("moved = %v (%q, %v), want %v", moved, data, err, credential == "")
			}
			if _, err := os.Stat(old); credential != "" && err != nil {
				t.Fatalf("unimplied secret was moved: %v", err)
			}
		})
	}
}

// A request that renames and edits nothing is refused before loading.
func TestMigrationRefusesARequestThatChangesNothing(t *testing.T) {
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../derive/testdata/route-origin")); err != nil {
		t.Fatal(err)
	}
	err := cli.Call(nil, io.Discard, io.Discard, []string{"migrate", "node"}, cli.Values{"node": {"from=host-a,to=host-a"}}, cli.Settings{Root: root})
	if err == nil || !strings.Contains(err.Error(), "give a new node ID, network name, or address") {
		t.Fatalf("error = %v, want the nothing-to-change refusal", err)
	}
}

// Applying a migration whose target state is already in place changes no
// file and says so.
func TestMigrationApplyTwiceChangesNothing(t *testing.T) {
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../derive/testdata/route-origin")); err != nil {
		t.Fatal(err)
	}
	secrets := t.TempDir()
	testfixture.WriteFile(t, filepath.Join(secrets, "host-b/gate-01/web/host-a/monitor-01/default"), "synthetic-token")
	flags := cli.Values{
		"apply": {"true"}, "yes": {"true"}, "node": {"from=host-a,to=host-a"},
		"instance": {"from=monitor-01,to=watch-01"},
	}
	settings := cli.Settings{Root: root, Secrets: secrets}
	if err := cli.Call(nil, io.Discard, io.Discard, []string{"migrate", "node"}, flags, settings); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(root, "routes.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := cli.Call(nil, &out, io.Discard, []string{"migrate", "node"}, flags, settings); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "already present; no files changed") {
		t.Fatalf("second apply said %q", out.String())
	}
	after, err := os.ReadFile(filepath.Join(root, "routes.yaml"))
	if err != nil || string(after) != string(before) {
		t.Fatalf("second apply changed routes.yaml: %v", err)
	}
}
