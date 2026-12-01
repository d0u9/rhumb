package derive_test

import (
	"encoding/json"
	"flag"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/internal/golden"
)

var update = flag.Bool("update", false, "rewrite model golden files")

func TestModelGolden(t *testing.T) {
	expected := map[string][]byte{}
	for name, root := range golden.Roots(t) {
		root = golden.FakeRoot(t, root)
		l, err := engine.Load(root)
		if err != nil {
			expected[filepath.Join(name, "load-error.golden")] = golden.NormalizeRoot(root, []byte(err.Error()+"\n"))
			continue
		}
		expected[name+".golden"] = []byte(dumpModel(t, root, l.Derived))
	}
	golden.CheckDir(t, filepath.Join("testdata", "model"), expected, *update)
}

func dumpModel(t *testing.T, root string, m *derive.Model) string {
	t.Helper()
	var out strings.Builder
	writeSection(t, &out, root, "edges", m.Edges)
	writeSection(t, &out, root, "grants", m.Grants)
	writeSection(t, &out, root, "export instances", m.ExportInstances)
	writeSection(t, &out, root, "links", m.Links)
	writeSection(t, &out, root, "link mappings", m.LinkMappings)
	return out.String()
}

func writeSection[T any](t *testing.T, out *strings.Builder, root, title string, entries []T) {
	t.Helper()
	rows := make([]string, 0, len(entries))
	for _, entry := range entries {
		// JSON serializes all exported fields and orders map keys.
		data, err := json.Marshal(entry)
		if err != nil {
			t.Fatalf("%s: %v", title, err)
		}
		rows = append(rows, string(golden.NormalizeRoot(root, data)))
	}
	slices.Sort(rows)
	out.WriteString("[" + title + "]\n")
	for _, row := range rows {
		out.WriteString(row)
		out.WriteByte('\n')
	}
}
