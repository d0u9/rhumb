package migrate

import (
	"path/filepath"
	"strings"
	"testing"

	yaml "gopkg.in/yaml.v3"

	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/internal/testfixture"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

func TestCompareExportFilesDistinguishesNestedOutputs(t *testing.T) {
	oldFiles := []engine.File{{Path: "srv/service/instance/a/config.yaml", Bytes: []byte("old")}, {Path: "srv/service/instance/b/config.yaml", Bytes: []byte("same")}}
	newFiles := []engine.File{{Path: "srv/service/instance/a/config.yaml", Bytes: []byte("new")}, {Path: "srv/service/instance/b/config.yaml", Bytes: []byte("same")}}
	changes := compareExportFiles(oldFiles, newFiles)
	if len(changes) != 1 || changes[0] != "update srv/service/instance/a/config.yaml (content or mode changed)" {
		t.Fatalf("changes = %v", changes)
	}
}

func TestCompareExportFilesExplainsPathOnlyChange(t *testing.T) {
	changes := compareExportFiles(
		[]engine.File{{Path: "node-4/samba/samba-network-4-01/smbpasswd", Bytes: []byte("same")}},
		[]engine.File{{Path: "node-8/samba/samba-network-4-01/smbpasswd", Bytes: []byte("same")}},
	)
	if len(changes) != 1 || changes[0] != "export path node-4/samba/samba-network-4-01/smbpasswd -> node-8/samba/samba-network-4-01/smbpasswd (content unchanged)" {
		t.Fatalf("changes = %v", changes)
	}
}

func TestReportServiceReferencesFlagsUnchangedInstanceID(t *testing.T) {
	root := t.TempDir()
	rep := &migrationReport{}
	err := reportServiceReferences(rep, root, "node-4-server-linux-01", inventory.Node{
		Path:      "nodes/home/server.yaml",
		Instances: []inventory.Instance{{ID: "samba-network-4-01", Path: "nodes/home/server.yaml"}},
	}, nil, []Rename{{From: "network-4", To: "network-8"}}, nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.InstanceIDs) != 1 || !strings.Contains(rep.InstanceIDs[0], "`samba-network-4-01` contains `network-4`") {
		t.Fatalf("instance IDs = %v", rep.InstanceIDs)
	}
}

func TestMigrateInstanceRenameRejectsCollision(t *testing.T) {
	inv := &inventory.Root{Nodes: []inventory.Node{{ID: "srv", Instances: []inventory.Instance{
		{ID: "old", Service: "samba"}, {ID: "taken", Service: "samba"},
	}}}}
	g := resolve.Resolve(inv)
	_, _, err := renameMigrationInstances(inv, g, 0, inv.Nodes[0].ID, []Rename{{From: "old", To: "taken"}})
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("error = %v", err)
	}
}

func TestRouteRenameUpdatesTypedReferencesWithoutMutatingSource(t *testing.T) {
	old := &inventory.Root{
		Routes: map[string]inventory.Route{"network-4-rss": {Hops: []string{"caddy:http", "rss:web"}}},
		Users:  map[string]inventory.User{"dana": {Access: []string{"network-4-rss"}, Credentials: map[string]inventory.Credential{"default": {Access: []string{"network-4-rss"}}}}},
		Nodes:  []inventory.Node{{ID: "laptop", Path: "nodes/laptop.yaml", Profiles: map[string]inventory.Profile{"browser": {Access: []string{"network-4-rss"}}}}},
	}
	copyOf := old.Clone()
	refs, _, err := renameMigrationRoutes(copyOf, []Rename{{From: "network-4-rss", To: "network-8-rss"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(refs["network-4-rss"]) != 4 || copyOf.Users["dana"].Access[0] != "network-8-rss" || copyOf.Users["dana"].Credentials["default"].Access[0] != "network-8-rss" || copyOf.Nodes[0].Profiles["browser"].Access[0] != "network-8-rss" {
		t.Fatalf("renamed snapshot = %+v, refs = %v", copyOf, refs)
	}
	if old.Users["dana"].Access[0] != "network-4-rss" || old.Nodes[0].Profiles["browser"].Access[0] != "network-4-rss" {
		t.Fatal("source inventory was mutated")
	}
}

func TestRenameInventoryNetworkUpdatesAllTypedReferencesWithoutMutatingSource(t *testing.T) {
	old := &inventory.Root{
		Networks: []string{"network-4", "internet"},
		Nodes: []inventory.Node{{ID: "server", Path: "nodes/home/server.yaml", Host: "host-a"},
			{ID: "phone", Path: "nodes/alice/phone.yaml", Host: "host-b"}},
		Devices: map[string]inventory.Device{"switch-1": {Attachment: inventory.Attachment{Interfaces: map[string]inventory.Interface{"en": {Addresses: map[string]inventory.InterfaceAddress{"v4": {Network: "network-4", IP: "10.0.1.9"}}}}}}},
		Hosts:   map[string]inventory.Host{"host-a": {Endpoints: map[string]inventory.Endpoint{"network-4": {Address: "10.0.1.4"}}}, "host-b": {Reaches: []string{"network-4"}}},
		Users: map[string]inventory.User{"alice": {Credentials: map[string]inventory.Credential{
			"first": {Reaches: []string{"network-4"}}, "second": {Reaches: []string{"network-4"}},
		}}},
	}
	copyOf := old.Clone()
	refs, _, err := renameInventoryNetwork(copyOf, "network-4", "network-8")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 6 || copyOf.Devices["switch-1"].Interfaces["en"].Addresses["v4"].Network != "network-8" || copyOf.Networks[0] != "network-8" || copyOf.Hosts["host-a"].Endpoints["network-8"].Address != "10.0.1.4" || copyOf.Hosts["host-b"].Reaches[0] != "network-8" || copyOf.Users["alice"].Credentials["first"].Reaches[0] != "network-8" || copyOf.Users["alice"].Credentials["second"].Reaches[0] != "network-8" {
		t.Fatalf("renamed snapshot = %+v, refs = %v", copyOf, refs)
	}
	if old.Devices["switch-1"].Interfaces["en"].Addresses["v4"].Network != "network-4" || old.Networks[0] != "network-4" || old.Hosts["host-a"].Endpoints["network-4"].Address != "10.0.1.4" || old.Hosts["host-b"].Reaches[0] != "network-4" || old.Users["alice"].Credentials["first"].Reaches[0] != "network-4" {
		t.Fatal("source inventory was mutated")
	}
}

func TestMigrateInstanceRenameRewritesDialsOnEveryNode(t *testing.T) {
	inv := &inventory.Root{Nodes: []inventory.Node{
		{ID: "srv", Instances: []inventory.Instance{
			{ID: "srv/rss-old", Service: "freshrss", Path: "nodes/srv.yaml"},
			{ID: "srv/digest", Service: "ai-digest", Path: "nodes/srv.yaml", Dials: map[string]string{"rss": "srv/rss-old:http", "llm": "srv/llm:api"}},
		}},
		{ID: "other", Instances: []inventory.Instance{
			{ID: "other/reader", Service: "reader", Path: "nodes/other.yaml", Dials: map[string]string{"feed": "srv/rss-old:http"}},
		}},
	}}
	original := inv.Nodes[1].Instances[0].Dials
	inv = inv.Clone()
	g := resolve.Resolve(inv)
	refs, _, err := renameMigrationInstances(inv, g, 0, inv.Nodes[0].ID, []Rename{{From: "rss-old", To: "rss-new"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := inv.Nodes[0].Instances[1].Dials; got["rss"] != "srv/rss-new:http" || got["llm"] != "srv/llm:api" {
		t.Fatalf("digest dials = %v", got)
	}
	if got := inv.Nodes[1].Instances[0].Dials["feed"]; got != "srv/rss-new:http" {
		t.Fatalf("reader dial = %q", got)
	}
	if original["feed"] != "srv/rss-old:http" {
		t.Fatal("rename changed the source inventory's dials")
	}
	if !strings.Contains(strings.Join(refs["rss-old"], "\n"), "nodes/other.yaml: reader.dials.feed") {
		t.Fatalf("refs = %v", refs["rss-old"])
	}
}

func TestMigrationEditsRewriteDialValue(t *testing.T) {
	root := t.TempDir()
	testfixture.WriteFile(t, filepath.Join(root, "nodes", "srv.yaml"), `id: srv
instances:
  - id: digest
    service: ai-digest
    dials:
      rss: rss-old:http # the reader
`)
	m := migrationYAML{root: root, files: map[string]*migrationYAMLFile{}}
	change := resolve.Change{
		Ref: resolve.Ref{File: "nodes/srv.yaml", Path: append(inventory.InstancePath("nodes/srv.yaml", "nodes/srv.yaml", "digest"), "dials", "rss")},
		Old: "srv/rss-old:http", New: "srv/rss-new:http",
	}
	if err := m.applyChange(change, nil); err != nil {
		t.Fatal(err)
	}
	file := m.files["nodes/srv.yaml"]
	data, err := yaml.Marshal(&file.doc)
	if err != nil || !file.changed || !strings.Contains(string(data), "rss: rss-new:http # the reader") {
		t.Fatalf("changed %v, err %v:\n%s", file.changed, err, data)
	}
}
