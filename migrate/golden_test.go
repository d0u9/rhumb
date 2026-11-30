package migrate_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/cli"
	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/migrate"
)

var updateMigrate = flag.Bool("update", false, "write the initial migration golden baseline")

func TestMigrateGolden(t *testing.T) {
	expected := map[string][]byte{}
	for _, scenario := range []string{"relocate", "replace"} {
		t.Run(scenario, func(t *testing.T) {
			root, secrets := migrationGoldenRoot(t)
			flags := map[string]string{
				"node": "from=node-1,to=node-0", "scenario": scenario,
				"network":   `["from=internet,to=wan"]`,
				"instance":  `["from=example-server,to=example-renamed"]`,
				"published": `["instance=example-server,port=main,to=new.example.com"]`,
				"host-edit": `[{"kind":"ip","interface":"wired","address":"primary","from":"192.0.2.10","to":"192.0.2.30"},{"kind":"mac","interface":"wired","from":"02:00:00:00:00:11","to":"02:00:00:00:00:31"}]`,
			}
			var report bytes.Buffer
			if err := cli.Migrate(nil, &report, []string{"node"}, flags, cli.Settings{Root: root, Secrets: secrets}); err != nil {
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
			flags["apply"], flags["yes"] = "true", "true"
			if err := cli.Migrate(nil, &bytes.Buffer{}, []string{"node"}, flags, cli.Settings{Root: root, Secrets: secrets}); err != nil {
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
			sort.Strings(paths)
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
	checkMigrationGoldenDir(t, filepath.Join("testdata"), expected)
}

func migrationGoldenRoot(t *testing.T) (string, string) {
	t.Helper()
	root, secrets := t.TempDir(), t.TempDir()
	for name, data := range migrationGoldenFiles(t, filepath.Join("testdata", "root")) {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	l, err := engine.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range engine.ImpliedSecrets(l.Inv, l.Manifests, l.Derived) {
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
func checkMigrationGoldenDir(t *testing.T, base string, expected map[string][]byte) {
	t.Helper()
	for name, want := range expected {
		path := filepath.Join(base, name)
		if *updateMigrate {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, want, 0o644); err != nil {
				t.Fatal(err)
			}
		} else {
			got, err := os.ReadFile(path)
			if err != nil {
				t.Errorf("%s: %v", name, err)
			} else if !bytes.Equal(got, want) {
				t.Errorf("%s differs\nwant:\n%s\ngot:\n%s", name, got, want)
			}
		}
	}
	if err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path == filepath.Join(base, "root") {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(base, path)
		if err != nil {
			return err
		}
		if _, ok := expected[rel]; !ok {
			t.Errorf("stale golden: %s", path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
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
