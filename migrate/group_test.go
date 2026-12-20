package migrate_test

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/d0u9/rhumb/cli"
	"github.com/d0u9/rhumb/internal/testfixture"
)

func TestMigrationMovesGroupedNodeAndCredentials(t *testing.T) {
	root, secrets := t.TempDir(), t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../derive/testdata/route-origin")); err != nil {
		t.Fatal(err)
	}
	prepareMigrationGroup(t, root)
	old := "host-b/gate-01/web/host/host-a/monitor-01/default"
	next := "host-b/gate-01/web/lab/lab-a/monitor-01/default"
	previousTime := time.Unix(600, 0)
	testfixture.WriteFile(t, filepath.Join(secrets, old), "synthetic-token\n# preserve the comment\n")
	testfixture.WriteFile(t, filepath.Join(secrets, old+".previous"), "synthetic-previous\n")
	if err := os.Chtimes(filepath.Join(secrets, old+".previous"), previousTime, previousTime); err != nil {
		t.Fatal(err)
	}

	var preview bytes.Buffer
	args := []string{"migrate", "node"}
	values := cli.Values{"node": {"from=host-a,to=lab-a"}}
	settings := cli.Settings{Root: root, Secrets: secrets}
	if err := cli.Call(nil, &preview, io.Discard, args, values, settings); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(preview.String(), next) {
		t.Fatalf("preview omitted %s", next)
	}
	values["apply"], values["yes"] = []string{"true"}, []string{"true"}
	if err := cli.Call(nil, io.Discard, io.Discard, args, values, settings); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"", ".previous"} {
		want, err := os.ReadFile(filepath.Join(secrets, old+secret))
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(secrets, next+secret))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("moved %s bytes differ: %v", next+secret, err)
		}
	}
	info, err := os.Stat(filepath.Join(secrets, next+".previous"))
	if err != nil || !info.ModTime().Equal(previousTime) {
		t.Fatalf("rotation timestamp changed: %v %v", info, err)
	}
	if _, err := os.Stat(filepath.Join(root, "nodes/lab/senders/monitor.yaml")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "nodes/host/senders/monitor.yaml")); !os.IsNotExist(err) {
		t.Fatalf("original external instance file should be moved: %v", err)
	}
}

func prepareMigrationGroup(t *testing.T, root string) {
	t.Helper()
	group := filepath.Join(root, "nodes", "host")
	if err := os.Mkdir(group, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"host-a", "host-b"} {
		if err := os.Rename(filepath.Join(root, "nodes", id+".yaml"), filepath.Join(group, id+".yaml")); err != nil {
			t.Fatal(err)
		}
	}
	testfixture.WriteFile(t, filepath.Join(root, "naming.yaml"), "match:\n  nodes: '(?P<group>[a-z]+)-[a-z]+'\n")
	testfixture.WriteFile(t, filepath.Join(group, "host-a.yaml"), "id: host-a\nhost: host-a\ninstances: {directory: senders}\n")
	testfixture.WriteFile(t, filepath.Join(group, "senders/monitor.yaml"), "id: monitor-01\nservice: example-monitor\n")
}

func TestMigrationRefusesUnsupportedExternalDirectoryMoves(t *testing.T) {
	for _, pair := range []struct{ kind, why string }{
		{"empty", "cannot move empty instance directory"},
		{"shared", "share it"},
	} {
		t.Run(pair.kind, func(t *testing.T) {
			root := t.TempDir()
			if err := os.CopyFS(root, os.DirFS("../derive/testdata/route-origin")); err != nil {
				t.Fatal(err)
			}
			prepareMigrationGroup(t, root)
			testfixture.WriteFile(t, filepath.Join(root, "routes.yaml"), "routes: {}\n")
			testfixture.WriteFile(t, filepath.Join(root, "users.yaml"), "users: {}\n")
			switch pair.kind {
			case "empty":
				testfixture.WriteFile(t, filepath.Join(root, "nodes/host/senders/monitor.yaml"), "[]\n")
			case "shared":
				testfixture.WriteFile(t, filepath.Join(root, "nodes/host/host-b.yaml"), "id: host-b\nhost: host-b\ninstances: {directory: senders}\n")
			}
			const source = "nodes/host/host-a.yaml"
			before, err := os.ReadFile(filepath.Join(root, source))
			if err != nil {
				t.Fatal(err)
			}
			err = cli.Call(nil, io.Discard, io.Discard, []string{"migrate", "node"}, cli.Values{
				"node": {"from=host-a,to=lab-a"}, "apply": {"true"}, "yes": {"true"},
			}, cli.Settings{Root: root, Secrets: t.TempDir()})
			if err == nil || !strings.Contains(err.Error(), pair.why) {
				t.Fatalf("expected %q, got %v", pair.why, err)
			}
			after, err := os.ReadFile(filepath.Join(root, source))
			if err != nil || !bytes.Equal(after, before) {
				t.Fatalf("original node was edited: %v", err)
			}
		})
	}
}
