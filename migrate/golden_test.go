package migrate_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/d0u9/rhumb/cli"
	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/internal/golden"
	"github.com/d0u9/rhumb/migrate"
)

var updateMigrate = flag.Bool("update", false, "write the initial migration golden baseline")

func TestMigrateGolden(t *testing.T) {
	expected := map[string][]byte{}
	for _, scenario := range []string{"relocate", "replace"} {
		t.Run(scenario, func(t *testing.T) {
			root, secrets := migrationGoldenRoot(t)
			flags := cli.Values{
				"node": {"from=node-1,to=node-0"}, "scenario": {scenario},
				"network":   {"from=internet,to=wan"},
				"instance":  {"from=example-server,to=example-renamed"},
				"published": {"instance=example-server,port=main,to=new.example.com"},
				"host-edit": {`[{"kind":"ip","interface":"wired","address":"primary","from":"192.0.2.10","to":"192.0.2.30"},{"kind":"mac","interface":"wired","from":"02:00:00:00:00:11","to":"02:00:00:00:00:31"}]`},
			}
			var report bytes.Buffer
			if err := cli.Call(nil, &report, io.Discard, []string{"migrate", "node"}, flags, cli.Settings{Root: root, Secrets: secrets}); err != nil {
				t.Fatal(err)
			}
			normalize := func(s string) []byte {
				return []byte(strings.NewReplacer(root, "<root>", secrets, "<secrets>").Replace(s))
			}
			expected[scenario+"/report.golden"] = normalize(report.String())
			if i := strings.Index(report.String(), "## 3. Procedure"); i >= 0 {
				expected[scenario+"/checklist.golden"] = normalize(report.String()[i:])
			} else {
				t.Fatal("report contains no migration checklist")
			}
			var snapshot bytes.Buffer
			err := migrate.Snapshot(&snapshot, migrate.Options{Root: root, Secrets: secrets, Node: migrate.Rename{"node-1", "node-0"}, Networks: []migrate.Rename{{"internet", "wan"}}, Instances: []migrate.Rename{{"example-server", "example-renamed"}}, Published: []migrate.PublishedChange{{Instance: "example-server", Port: "main", To: "new.example.com"}}, Hosts: []migrate.HostChange{{Kind: "ip", Interface: "wired", Address: "primary", From: "192.0.2.10", To: "192.0.2.30"}, {Kind: "mac", Interface: "wired", From: "02:00:00:00:00:11", To: "02:00:00:00:00:31"}}, Scenario: scenario}, func(before, after engine.Loaded) bool {
				for _, side := range []struct {
					name   string
					loaded engine.Loaded
				}{{"before", before}, {"after", after}} {
					fmt.Fprintln(&snapshot, side.name)
					for _, n := range side.loaded.Inv.Nodes {
						fmt.Fprintf(&snapshot, "node=%s host=%s networks=%v\n", n.ID, n.Host, n.Networks)
						for _, inst := range n.Instances {
							fmt.Fprintf(&snapshot, " instance=%s service=%s dials=%v ports=%v\n", inst.ID, inst.Service, inst.Dials, inst.Ports)
						}
					}
					host, err := json.Marshal(side.loaded.Inv.Hosts["host-a"])
					if err != nil {
						t.Fatal(err)
					}
					fmt.Fprintf(&snapshot, "host=%s\n", host)
				}
				return true
			})
			if err != nil {
				t.Fatal(err)
			}
			expected[scenario+"/snapshot.golden"] = normalize(snapshot.String())
			original := migrationGoldenFiles(t, root)
			flags["apply"], flags["yes"] = []string{"true"}, []string{"true"}
			if err := cli.Call(nil, &bytes.Buffer{}, io.Discard, []string{"migrate", "node"}, flags, cli.Settings{Root: root, Secrets: secrets}); err != nil {
				t.Fatal(err)
			}
			current := migrationGoldenFiles(t, root)
			var applied bytes.Buffer
			// WalkDir yields lexical order, including deleted files from the original tree.
			names := map[string]bool{}
			for p := range original {
				names[p] = true
			}
			for p := range current {
				names[p] = true
			}
			var paths []string
			for p := range names {
				paths = append(paths, p)
			}
			slices.Sort(paths)
			for _, p := range paths {
				if !bytes.Equal(original[p], current[p]) {
					fmt.Fprintf(&applied, "--- %s\n", p)
					if data, ok := current[p]; ok {
						applied.Write(data)
					} else {
						applied.WriteString("(deleted)\n")
					}
				}
			}
			applied.WriteString("--- secrets\n")
			if err := filepath.WalkDir(secrets, func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				rel, err := filepath.Rel(secrets, path)
				fmt.Fprintln(&applied, filepath.ToSlash(rel))
				return err
			}); err != nil {
				t.Fatal(err)
			}
			expected[scenario+"/apply.golden"] = normalize(applied.String())
		})
	}
	golden.CheckDir(t, "testdata", expected, *updateMigrate)
}

func migrationGoldenRoot(t *testing.T) (string, string) {
	t.Helper()
	root, secrets := t.TempDir(), t.TempDir()
	if err := os.CopyFS(root, os.DirFS(filepath.Join("testdata", "root"))); err != nil {
		t.Fatal(err)
	}
	l, err := engine.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range engine.ImpliedSecrets(l.Derived) {
		file := filepath.Join(secrets, p.String())
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(p.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root, secrets
}

func migrationGoldenFiles(t *testing.T, root string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".rhumb-migration-") {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		files[filepath.ToSlash(rel)] = data
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}
func TestApplyConfirmsThePreparedPreview(t *testing.T) {
	root, secrets := migrationGoldenRoot(t)
	before, err := migrate.InputDigest(root)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	confirmed := false
	o := migrate.Options{Root: root, Secrets: secrets, Node: migrate.Rename{From: "node-1", To: "node-0"}, Confirm: func(prompt string) (bool, error) {
		confirmed = true
		if prompt != "Apply these local inventory edits? [y/N] " || !strings.Contains(out.String(), "> Preview before apply.") {
			t.Fatal("confirmation did not receive the prepared apply preview")
		}
		return false, nil
	}}
	if err := migrate.Apply(&out, o); err != nil {
		t.Fatal(err)
	}
	after, err := migrate.InputDigest(root)
	if err != nil {
		t.Fatal(err)
	}
	if !confirmed || before != after || !strings.Contains(out.String(), "Migration cancelled; no files changed.") {
		t.Fatal("declining the typed plan changed inventory or skipped confirmation")
	}
}

func TestMigrationNodeRenameCanChangeOrder(t *testing.T) {
	root, secrets := migrationGoldenRoot(t)
	o := migrate.Options{Root: root, Secrets: secrets, Node: migrate.Rename{From: "node-2", To: "node-0"}, Confirm: func(string) (bool, error) { return true, nil }}
	if err := migrate.Apply(io.Discard, o); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "nodes", "node-0.yaml")); err != nil {
		t.Fatal(err)
	}
}

func TestMigrationRejectsRepeatedRouteTargetInPreviewAndApply(t *testing.T) {
	o := migrate.Options{Routes: []migrate.Rename{{From: "example-a", To: "example-c"}, {From: "example-b", To: "example-c"}}}
	for _, run := range []func() error{
		func() error { return migrate.Snapshot(io.Discard, o, nil) },
		func() error { return migrate.Apply(io.Discard, o) },
	} {
		if err := run(); err == nil || !strings.Contains(err.Error(), `route: destination "example-c" given more than once`) {
			t.Fatalf("want duplicate route refusal, got %v", err)
		}
	}
}

func TestMigrationRefusesMalformedPublishedAndHostEdits(t *testing.T) {
	for name, tc := range map[string]struct {
		o    migrate.Options
		want string
	}{
		"published twice": {migrate.Options{Published: []migrate.PublishedChange{{"node-1/app", "web", "", "a.example.com"}, {"node-1/app", "web", "", "b.example.com"}}}, `published: port "node-1/app:web" given more than once`},
		"published path":  {migrate.Options{Published: []migrate.PublishedChange{{"node-1/app", "web", "", "a.example.com/x"}}}, "published:"},
		"host fields":     {migrate.Options{Hosts: []migrate.HostChange{{Kind: "mac", Interface: "lan", Address: "primary", From: "a", To: "b"}}}, "names the wrong fields"},
		"host kind":       {migrate.Options{Hosts: []migrate.HostChange{{Kind: "gateway", Network: "lan", From: "a", To: "b"}}}, `unknown host edit kind "gateway"`},
		"host twice": {migrate.Options{Hosts: []migrate.HostChange{
			{Kind: "ip", Interface: "lan", Address: "primary", From: "192.0.2.1", To: "192.0.2.2"},
			{Kind: "ip", Interface: "lan", Address: "primary", From: "192.0.2.1", To: "192.0.2.3"},
		}}, "given more than once"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, run := range []func() error{
				func() error { return migrate.Snapshot(io.Discard, tc.o, nil) },
				func() error { return migrate.Apply(io.Discard, tc.o) },
			} {
				if err := run(); err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("want %q, got %v", tc.want, err)
				}
			}
		})
	}
}

func TestMigrationCopiesPreviousCredentialWithRotationTime(t *testing.T) {
	root, secrets := migrationGoldenRoot(t)
	old := filepath.Join(secrets, "node-1/example-server/main/alice/default.previous")
	next := filepath.Join(secrets, "node-0/example-server/main/alice/default.previous")
	if err := os.WriteFile(old, []byte("synthetic previous"), 0600); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(old, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	o := migrate.Options{Root: root, Secrets: secrets, Node: migrate.Rename{From: "node-1", To: "node-0"}, Confirm: func(string) (bool, error) { return true, nil }}
	if err := migrate.Apply(io.Discard, o); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(next)
	if err != nil || string(data) != "synthetic previous" {
		t.Fatalf("previous credential copy: %v", err)
	}
	info, err := os.Stat(next)
	if err != nil || !info.ModTime().Equal(stamp) {
		t.Fatalf("rotation time was not kept: %v", err)
	}
}

func TestTypedMigrationRejectsQualifiedInstanceDestination(t *testing.T) {
	o := migrate.Options{Instances: []migrate.Rename{{From: "example-app", To: "extra/example-app"}}}
	if err := migrate.Apply(io.Discard, o); err == nil || !strings.Contains(err.Error(), `instance: destination "extra/example-app": want a plain instance ID`) {
		t.Fatalf("want plain instance ID refusal, got %v", err)
	}
}

func TestMigrationCombinesNodeAndScopedRouteRename(t *testing.T) {
	root, secrets := migrationGoldenRoot(t)
	if err := os.Remove(filepath.Join(root, "users.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "routes.yaml"), []byte("routes:\n  node-1:\n    example-route:\n      hops: [node-1/example-server:main]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	o := migrate.Options{Root: root, Secrets: secrets, Node: migrate.Rename{From: "node-1", To: "node-0"}, Routes: []migrate.Rename{{From: "node-1/example-route", To: "example-next"}}, Confirm: func(string) (bool, error) { return true, nil }}
	for range 2 {
		if err := migrate.Apply(io.Discard, o); err != nil {
			t.Fatal(err)
		}
	}
	l, err := engine.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := l.Inv.Routes["node-0/example-next"]; !ok {
		t.Fatalf("route destinations: %v", l.Inv.Routes)
	}
}

func TestMigrationRefusesDestinationOnlyPrevious(t *testing.T) {
	root, secrets := migrationGoldenRoot(t)
	next := filepath.Join(secrets, "node-0/example-server/main/alice/default.previous")
	if err := os.MkdirAll(filepath.Dir(next), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(next, []byte("synthetic"), 0o600); err != nil {
		t.Fatal(err)
	}
	o := migrate.Options{Root: root, Secrets: secrets, Node: migrate.Rename{From: "node-1", To: "node-0"}}
	if err := migrate.Apply(io.Discard, o); err == nil || !strings.Contains(err.Error(), "has no source") {
		t.Fatalf("expected unmatched rotation file refusal, got %v", err)
	}
}
