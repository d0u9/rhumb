package migrate_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/cli"
	"github.com/d0u9/rhumb/internal/testfixture"
	"github.com/d0u9/rhumb/inventory"
	. "github.com/d0u9/rhumb/migrate"
)

func applyHostMigration(t *testing.T, root, secrets string, flags cli.Values) string {
	t.Helper()
	flags["apply"], flags["yes"] = []string{"true"}, []string{"true"}
	var out bytes.Buffer
	if err := cli.Call(nil, &out, []string{"migrate", "node"}, flags, cli.Settings{Root: root, Secrets: secrets}); err != nil {
		t.Fatalf("migration: %v\n%s", err, out.String())
	}
	return out.String()
}

func TestHostMigrationExplicitEmptyMAC(t *testing.T) {
	root, secrets := testfixture.BuildExportableRoot(t)
	testfixture.WriteFile(t, filepath.Join(root, "hosts.yaml"), `hosts:
  host-a:
    interfaces:
      lan:
        mac: "" # keep this note
        addresses:
          primary: {network: internet, ip: 203.0.113.10}
    endpoints:
      internet: {from: {interface: lan, address: primary}}
`)
	changes, _ := json.Marshal([]HostChange{{Kind: "mac", Interface: "lan", From: "(none)", To: "02:00:00:00:00:31"}})
	applyHostMigration(t, root, secrets, cli.Values{"node": {"from=srv,to=srv"}, "host-edit": {string(changes)}})
	data, err := os.ReadFile(filepath.Join(root, "hosts.yaml"))
	if err != nil || bytes.Count(data, []byte("mac:")) != 1 || !bytes.Contains(data, []byte("# keep this note")) {
		t.Fatalf("MAC edit lost source structure: %s (%v)", data, err)
	}
}
func TestHostTypedEditsAndNetworkRename(t *testing.T) {
	root, secrets := testfixture.BuildExportableRoot(t)
	path := filepath.Join(root, "hosts.yaml")
	testfixture.WriteFile(t, path, `hosts:
  host-a:
    interfaces:
      wired:
        mac: "02:00:00:00:00:11"
        addresses:
          primary: {network: internet, ip: 203.0.113.10, dhcp_reservation: true, names: [host-a.example.test]}
          secondary: {network: internet, ip: 203.0.113.12}
    endpoints:
      internet:
        from: {interface: wired, address: primary}
      home: {address: host-a.home.test}
    reaches: [home]
`)
	testfixture.WriteFile(t, filepath.Join(root, "networks.yaml"), "networks: [{name: internet}, {name: home}]\nuniversal: internet\n")
	changes := []HostChange{{Kind: "ip", Interface: "wired", Address: "primary", From: "203.0.113.10", To: "203.0.113.20"}, {Kind: "mac", Interface: "wired", From: "02:00:00:00:00:11", To: "02:00:00:00:00:21"}, {Kind: "target", Network: "internet", From: "wired/primary", To: "wired/secondary"}, {Kind: "endpoint", Network: "home", From: "host-a.home.test", To: "host-b.home.test"}}
	raw, _ := json.Marshal(changes)
	flags := cli.Values{"node": {"from=srv,to=srv"}, "host-edit": {string(raw)}}
	applyHostMigration(t, root, secrets, flags)
	inv, err := inventory.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	h := inv.Hosts["host-a"]
	i := h.Interfaces["wired"]
	if i.Addresses["primary"].IP != "203.0.113.20" || i.MAC != "02:00:00:00:00:21" || inv.Nodes[0].Networks["internet"] != "203.0.113.12" || h.Endpoints["home"].Address != "host-b.home.test" {
		t.Fatalf("wrong edited host: %+v", h)
	}
	if out := applyHostMigration(t, root, secrets, flags); !strings.Contains(out, "already present") {
		t.Fatal("typed edit retry not recognized")
	}
	applyHostMigration(t, root, secrets, cli.Values{"node": {"from=srv,to=srv-next"}, "network": {"from=internet,to=wan"}})
	inv, err = inventory.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	h = inv.Hosts["host-a"]
	if inv.Nodes[0].Host != "host-a" || inv.Nodes[0].ID != "srv-next" || h.Interfaces["wired"].Addresses["primary"].Network != "wan" || h.Endpoints["wan"].From == nil {
		t.Fatalf("rename changed host identity or missed refs: %+v", inv.Nodes[0])
	}
	if _, ok := h.Endpoints["internet"]; ok {
		t.Fatal("old endpoint scope remains")
	}
	applyHostMigration(t, root, secrets, cli.Values{"node": {"from=srv-next,to=srv-next"}, "network": {"from=home,to=lan"}})
	inv, err = inventory.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	h = inv.Hosts["host-a"]
	if !reflect.DeepEqual(h.Reaches, []string{"lan"}) || h.Endpoints["lan"].Address != "host-b.home.test" {
		t.Fatalf("network rename missed reachability/literal scope: %+v", h)
	}
}
