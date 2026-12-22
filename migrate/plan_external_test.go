package migrate_test

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/d0u9/rhumb/cli"
	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/internal/testfixture"
	"github.com/d0u9/rhumb/inventory"
)

func TestMigrateNodePreviewShowsChangedEdgeWithoutWriting(t *testing.T) {
	root, secrets := testfixture.BuildExportableRoot(t)
	path := filepath.Join(root, "nodes", "srv.yaml")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err = cli.Call(nil, &out, io.Discard, []string{"migrate", "node"}, cli.Values{
		"node": {"from=srv,to=srv08"}, "host-edit": {`[{"kind":"endpoint","network":"internet","from":"203.0.113.10","to":"203.0.113.8"}]`},
	}, cli.Settings{Root: root, Secrets: secrets})
	if err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"| Node ID | `srv` | `srv08` |", "| Host endpoint internet | `203.0.113.10` | `203.0.113.8` |", "### Route edges\n\n| Edge |", "#### `srv08`", "| `hysteria2/u-node-group-09` | `config.yaml` | bundle path moves; **content changed** |", "#### `friend-a`", "| `hysteria2/yak-default-sea-hysteria2-link` | `share.txt` | content changed |", "rhumb export instance:'yak-default-sea-hysteria2-link'", "### Secret paths\n\n- added: `srv08/u-node-group-09/main/friend-a/default`\n- removed: `srv/u-node-group-09/main/friend-a/default`", "No inventory, secret or DNS change has been made"} {
		if !strings.Contains(got, want) {
			t.Errorf("preview missing %q:\n%s", want, got)
		}
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("preview changed the node file")
	}
}

func TestMigrationReportMarksTemplateForReview(t *testing.T) {
	root, secrets := testfixture.BuildExportableRoot(t)
	path := filepath.Join(root, "services", "hysteria2", "templates", "setup.sh.tmpl")
	testfixture.WriteFile(t, path, "# previous node srv\necho srv\n")
	var out bytes.Buffer
	err := cli.Call(nil, &out, io.Discard, []string{"migrate", "node"}, cli.Values{"node": {"from=srv,to=srv08"}}, cli.Settings{Root: root, Secrets: secrets})
	if err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"Old names in service files", "| `services/hysteria2/templates/setup.sh.tmpl:1` | 注释 | `srv` | `# previous node srv` |", "| `services/hysteria2/templates/setup.sh.tmpl:2` | 配置/模板内容 | `srv` | `echo srv` |"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in report:\n%s", want, got)
		}
	}
}

// A generated file can hold more than bufio.Scanner's 64 KiB on one line.
func TestMigrationReportReadsLongLines(t *testing.T) {
	root, secrets := testfixture.BuildExportableRoot(t)
	path := filepath.Join(root, "services", "hysteria2", "templates", "long.json.tmpl")
	testfixture.WriteFile(t, path, "first\r\n"+strings.Repeat("é", 100_000)+" on srv here "+strings.Repeat("y", 100_000)+"\nlast srv")
	var out bytes.Buffer
	err := cli.Call(nil, &out, io.Discard, []string{"migrate", "node"}, cli.Values{"node": {"from=srv,to=srv08"}}, cli.Settings{Root: root, Secrets: secrets})
	if err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"long.json.tmpl:2` | 配置/模板内容 | `srv` | `…é", "é on srv here y", "y…` |", "long.json.tmpl:3` | 配置/模板内容 | `srv` | `last srv` |"} {
		if !strings.Contains(got, want) {
			t.Errorf("report has no %q", want)
		}
	}
	if len(got) > 50_000 || !utf8.ValidString(got) {
		t.Errorf("report is %d bytes, valid UTF-8 %t", len(got), utf8.ValidString(got))
	}
}

func TestMigrationCutoverListsSameMachineStopAndStartInstances(t *testing.T) {
	root, secrets := testfixture.BuildExportableRoot(t)
	var out bytes.Buffer
	err := cli.Call(nil, &out, io.Discard, []string{"migrate", "node"}, cli.Values{
		"node":     {"from=srv,to=srv08"},
		"instance": {"from=u-node-group-09,to=u-node-group-0908"},
	}, cli.Settings{Root: root, Secrets: secrets})
	if err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{
		"### Phase 1 — Take services offline",
		"`hysteria2/u-node-group-09`",
		"### Phase 5 — Start services",
		"`hysteria2/u-node-group-0908`",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("cutover missing %q:\n%s", want, got)
		}
	}
	procedure := got[strings.Index(got, "## 3. Procedure"):]
	if strings.Contains(procedure[:strings.Index(procedure, "### Phase 2")], "hysteria2-link/") {
		t.Fatal("export handoff was treated as a runtime service")
	}
	if strings.Index(procedure, "`hysteria2/u-node-group-09`") > strings.Index(procedure, "`hysteria2/u-node-group-0908`") {
		t.Fatal("startup listed before shutdown")
	}
}

func TestMigratePublishedNamePreviewDoesNotWriteInventory(t *testing.T) {
	root, secrets := testfixture.BuildExportableRoot(t)
	path := filepath.Join(root, "nodes", "srv.yaml")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	testfixture.WriteFile(t, path, strings.Replace(string(before), "main: 443", "main: {port: 443, published: old.example.test}", 1))
	var out bytes.Buffer
	err = cli.Call(nil, &out, io.Discard, []string{"migrate", "node"}, cli.Values{
		"node": {"from=srv,to=srv"}, "published": {"instance=u-node-group-09,port=main,to=new.example.test"},
	}, cli.Settings{Root: root, Secrets: secrets})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "| Published name u-node-group-09:main | `old.example.test` | `new.example.test` |") || !strings.Contains(out.String(), "DNS records to inspect") || !strings.Contains(out.String(), "- Published name: `old.example.test` → `new.example.test`") {
		t.Fatalf("preview = %s", out.String())
	}
	after, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(after), "old.example.test") || strings.Contains(string(after), "new.example.test") {
		t.Fatalf("preview changed inventory: %s, %v", after, err)
	}
}

func TestMigrationAddressChangeReviewsUnchangedPublishedName(t *testing.T) {
	root, secrets := testfixture.BuildExportableRoot(t)
	path := filepath.Join(root, "nodes", "srv.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	testfixture.WriteFile(t, path, strings.Replace(string(data), "main: 443", "main: {port: 443, published: service.example.test}", 1))
	var out bytes.Buffer
	err = cli.Call(nil, &out, io.Discard, []string{"migrate", "node"}, cli.Values{
		"node": {"from=srv,to=srv08"}, "host-edit": {`[{"kind":"endpoint","network":"internet","from":"203.0.113.10","to":"203.0.113.8"}]`},
	}, cli.Settings{Root: root, Secrets: secrets})
	if err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{
		"DNS records to inspect",
		"**`service.example.test`** — `hysteria2/u-node-group-09` on port `main`",
		"- Ingress: route `sea` via `srv` → route `sea` via `srv08`",
		"`internet 203.0.113.10` → `internet 203.0.113.8`",
		"- [ ] `dig +short service.example.test`",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}
}

func TestExplicitMigrationFlagsNeedNode(t *testing.T) {
	root, secrets := testfixture.BuildExportableRoot(t)
	err := cli.Call(strings.NewReader(""), &bytes.Buffer{}, io.Discard, []string{"migrate", "node"}, cli.Values{
		"instance": {"from=u-node-group-09,to=u-node-group-0908"},
	}, cli.Settings{Root: root, Secrets: secrets})
	if err == nil || !strings.Contains(err.Error(), "names no source node") {
		t.Fatalf("error = %v", err)
	}
}

func TestMigratePreviewMarksMissingSecretsUncompared(t *testing.T) {
	root, secrets := testfixture.BuildExportableRoot(t)
	l, err := engine.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	paths := engine.ImpliedSecrets(l.Derived)
	if len(paths) == 0 {
		t.Fatal("fixture has no implied secrets")
	}
	if err := os.Remove(filepath.Join(secrets, paths[0].String())); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err = cli.Call(nil, &out, io.Discard, []string{"migrate", "node"}, cli.Values{
		"node": {"from=srv,to=srv08"}, "host-edit": {`[{"kind":"endpoint","network":"internet","from":"203.0.113.10","to":"203.0.113.8"}]`},
	}, cli.Settings{Root: root, Secrets: secrets})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "**not compared**") || !strings.Contains(out.String(), "Render comparison unavailable") {
		t.Fatalf("preview = %s", out.String())
	}
}

func TestMigratePreviewListsLiteralServiceNodeReferences(t *testing.T) {
	root, secrets := testfixture.BuildExportableRoot(t)
	testfixture.WriteFile(t, filepath.Join(root, "services", "hysteria2", "defaults.yaml"), "listen: :443\nlabel: srv\n")
	testfixture.WriteFile(t, filepath.Join(root, "services", "hysteria2", "templates", "server.yaml.tmpl"), "listen: {{ .listen }}\n# srv 203.0.113.10\n")
	var out bytes.Buffer
	err := cli.Call(nil, &out, io.Discard, []string{"migrate", "node"}, cli.Values{
		"node": {"from=srv,to=srv08"}, "host-edit": {`[{"kind":"endpoint","network":"internet","from":"203.0.113.10","to":"203.0.113.8"}]`},
	}, cli.Settings{Root: root, Secrets: secrets})
	if err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"Old names in service files", "| `services/hysteria2/defaults.yaml:2` | 配置/模板内容 | `srv` |", "| `services/hysteria2/templates/server.yaml.tmpl:2` | 注释 | `203.0.113.10` |"} {
		if !strings.Contains(got, want) {
			t.Errorf("preview missing %q:\n%s", want, got)
		}
	}
}

func TestMigrateNodePreviewRejectsUnknownNetwork(t *testing.T) {
	root, secrets := testfixture.BuildExportableRoot(t)
	err := cli.Call(nil, &bytes.Buffer{}, io.Discard, []string{"migrate", "node"}, cli.Values{
		"node": {"from=srv,to=srv08"}, "network": {"from=home,to=lan"},
	}, cli.Settings{Root: root, Secrets: secrets})
	if err == nil || !strings.Contains(err.Error(), `no address on network "home"`) {
		t.Fatalf("error = %v", err)
	}
}

func TestMigrateNodePreviewAllowsAddressOnlyChange(t *testing.T) {
	root, secrets := testfixture.BuildExportableRoot(t)
	var out bytes.Buffer
	err := cli.Call(nil, &out, io.Discard, []string{"migrate", "node"}, cli.Values{
		"node": {"from=srv,to=srv"}, "host-edit": {`[{"kind":"endpoint","network":"internet","from":"203.0.113.10","to":"203.0.113.8"}]`},
	}, cli.Settings{Root: root, Secrets: secrets})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "| Host endpoint internet | `203.0.113.10` | `203.0.113.8` |") {
		t.Fatalf("preview = %s", out.String())
	}
}

func TestMigrateNodePreviewRenamesNetworkAndAddress(t *testing.T) {
	root, secrets := testfixture.BuildExportableRoot(t)
	var out bytes.Buffer
	err := cli.Call(nil, &out, io.Discard, []string{"migrate", "node"}, cli.Values{
		"node": {"from=srv,to=srv08"}, "network": {"from=internet,to=wan"}, "host-edit": {`[{"kind":"endpoint","network":"internet","from":"203.0.113.10","to":"203.0.113.8"}]`},
	}, cli.Settings{Root: root, Secrets: secrets})
	if err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"| Network name | `internet` | `wan` |", "networks.yaml: networks", "networks.yaml: universal", "hosts.yaml: hosts.host-a.endpoints.internet", "| Host endpoint internet | `203.0.113.10` | `203.0.113.8` |"} {
		if !strings.Contains(got, want) {
			t.Errorf("preview missing %q:\n%s", want, got)
		}
	}
}

func TestMigrateNodePreviewHandlesMultipleNetworks(t *testing.T) {
	root, secrets := testfixture.BuildExportableRoot(t)
	testfixture.WriteTestHost(t, root, "host-a", inventory.Host{Endpoints: map[string]inventory.Endpoint{"network-4": {Address: "10.0.1.4"}, "tailnet": {Address: "10.0.2.4"}, "internet": {Address: "203.0.113.10"}}})
	testfixture.WriteFile(t, filepath.Join(root, "networks.yaml"), "networks: [{name: network-4}, {name: tailnet}, {name: internet}]\nuniversal: internet\n")
	var out bytes.Buffer
	err := cli.Call(nil, &out, io.Discard, []string{"migrate", "node"}, cli.Values{
		"node":      {"from=srv,to=srv08"},
		"network":   {"from=network-4,to=network-8"},
		"host-edit": {`[{"kind":"endpoint","network":"network-4","from":"10.0.1.4","to":"10.0.1.8"},{"kind":"endpoint","network":"tailnet","from":"10.0.2.4","to":"10.0.2.8"}]`},
	}, cli.Settings{Root: root, Secrets: secrets})
	if err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"| Network name | `network-4` | `network-8` |", "| Host endpoint network-4 | `10.0.1.4` | `10.0.1.8` |", "| Host endpoint tailnet | `10.0.2.4` | `10.0.2.8` |"} {
		if !strings.Contains(got, want) {
			t.Errorf("preview missing %q:\n%s", want, got)
		}
	}
}
