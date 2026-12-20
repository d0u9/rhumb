package validate_test

import (
	"bytes"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/d0u9/rhumb/cli"
	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/internal/golden"
	"github.com/d0u9/rhumb/validate"
)

var update = flag.Bool("update", false, "rewrite report golden files")

func TestReportGolden(t *testing.T) {
	dir := filepath.Join("testdata", "report")
	expected := map[string][]byte{}
	for name, root := range golden.Roots(t) {
		path, data := reportGolden(t, name, root)
		expected[path] = data
	}

	rootsDir := filepath.Join("testdata", "roots")
	roots, err := os.ReadDir(rootsDir)
	if err != nil {
		t.Fatal(err)
	}
	var ruleReports []string
	for _, entry := range roots {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		path, data := reportGolden(t, name, filepath.Join(rootsDir, name))
		if _, exists := expected[path]; exists {
			t.Fatalf("duplicate report golden %s", path)
		}
		expected[path] = data
		ruleReports = append(ruleReports, path)
	}
	golden.CheckDir(t, dir, expected, *update)
	checkRuleCoverage(t, dir, ruleReports)
}

func reportGolden(t *testing.T, name, source string) (string, []byte) {
	t.Helper()
	root := golden.FakeRoot(t, source)
	l, err := engine.Load(root)
	if err != nil {
		return filepath.Join(name, "load-error.golden"), golden.NormalizeRoot(root, []byte(err.Error()+"\n"))
	}

	var rows []string
	if name == "example-secret-store" {
		rows = secretStoreReport(t, root)
	} else {
		for _, issue := range validate.CheckModelRulesForTest(engine.CheckInput(l)) {
			rows = append(rows, issue.Message)
		}
	}

	for i, row := range rows {
		rows[i] = string(golden.NormalizeRoot(root, []byte(row)))
	}
	slices.Sort(rows)
	var report strings.Builder
	for _, row := range rows {
		report.WriteString(row)
		report.WriteByte('\n')
	}
	return name + ".golden", []byte(report.String())
}

// Rule 15 is reported by cli.Check. The same entry point passes the
// mtime of a synthetic .previous file to validate for rule 16.
func secretStoreReport(t *testing.T, root string) []string {
	t.Helper()
	store := t.TempDir()
	dir := filepath.Join(store, "host-a", "example-server", "web")
	for _, account := range []string{"alice", "bob"} {
		if err := os.MkdirAll(filepath.Join(dir, account), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	previous := filepath.Join(dir, "alice", "default.previous")
	for _, path := range []string{previous, filepath.Join(dir, "bob", "default")} {
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Half a day of margin keeps the reported number of whole days stable.
	old := time.Now().Add(-204 * time.Hour)
	if err := os.Chtimes(previous, old, old); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	var problems cli.ErrProblems
	if err := cli.Call(nil, &out, io.Discard, []string{"check"}, nil, cli.Settings{Root: root, Secrets: store}); err != nil && !errors.As(err, &problems) {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
}
