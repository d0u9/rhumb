package migrate_test

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/cli"
	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/internal/golden"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

// Renaming a process writes its key under `processes` and every member's
// `process`; the process loaded again has the new name and the same members.
func TestMigrationRenamesAProcess(t *testing.T) {
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../docs/fixtures/reverse-exit/variants/one-process/conf")); err != nil {
		t.Fatal(err)
	}
	nodePath := filepath.Join(root, "nodes", "cloud", "nce.yaml")
	data, err := os.ReadFile(nodePath)
	if err != nil {
		t.Fatal(err)
	}
	anchored := strings.Replace(string(data), "process: xray-nce", "process: &sharedprocess xray-nce", 1)
	anchored = strings.Replace(anchored, "process: xray-nce", "process: *sharedprocess", 1)
	if err := os.WriteFile(nodePath, []byte(anchored), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := engine.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	golden.AddContextTemplates(t, root, l.Manifests, l.ServiceDirs)
	secrets := t.TempDir()
	for _, path := range engine.ImpliedSecrets(l.Derived) {
		file := filepath.Join(secrets, path.String())
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("synthetic"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	err = cli.Call(nil, io.Discard, []string{"migrate", "node"}, cli.Values{
		"apply": {"true"}, "yes": {"true"}, "node": {"from=nce,to=nce"},
		"instance": {"from=xray-nce,to=example-proc", "from=relay-nce,to=example-member"},
	}, cli.Settings{Root: root, Secrets: secrets})
	if err != nil {
		t.Fatal(err)
	}
	inv, err := inventory.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(inv.Nodes, func(n inventory.Node) bool { return n.ID == "nce" })
	if i < 0 {
		t.Fatal("node nce is gone")
	}
	node := inv.Nodes[i]
	procs := resolve.Resolve(inv).Processes(node.ID)
	if _, old := node.ProcessDecls["xray-nce"]; old || len(procs) != 1 || procs[0].ID != "nce/example-proc" || len(procs[0].Members) != 2 {
		t.Fatalf("processes after rename: %+v, declarations %v", procs, node.ProcessDecls)
	}
	if _, err := os.Stat(filepath.Join(root, "nodes", "cloud", "nce.yaml")); err != nil {
		t.Fatal(err)
	}
}

// An alias of a renamed anchored value that is no reference would take the
// new name silently, so the migration refuses the file.
func TestMigrationRefusesAnchorAliasedOutsideReferences(t *testing.T) {
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../docs/fixtures/reverse-exit/variants/one-process/conf")); err != nil {
		t.Fatal(err)
	}
	nodePath := filepath.Join(root, "nodes", "cloud", "nce.yaml")
	data, err := os.ReadFile(nodePath)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(data), "process: xray-nce\n", "process: &sharedprocess xray-nce\n    values:\n      example-label: *sharedprocess\n", 1)
	if err := os.WriteFile(nodePath, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := engine.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	golden.AddContextTemplates(t, root, l.Manifests, l.ServiceDirs)
	err = cli.Call(nil, io.Discard, []string{"migrate", "node"}, cli.Values{
		"apply": {"true"}, "yes": {"true"}, "node": {"from=nce,to=nce"},
		"instance": {"from=xray-nce,to=example-proc"},
	}, cli.Settings{Root: root, Secrets: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "alias *sharedprocess") {
		t.Fatalf("want anchored alias refusal, got %v", err)
	}
	after, err := os.ReadFile(nodePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != text {
		t.Fatal("refused migration changed the node file")
	}
}
