package derive_test

import (
	"encoding/json"
	"flag"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/internal/golden"
	"github.com/d0u9/rhumb/resolve"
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
		expected[name+".golden"] = []byte(dumpModel(t, root, l))
	}
	golden.CheckDir(t, filepath.Join("testdata", "model"), expected, *update)
}

func dumpModel(t *testing.T, root string, l engine.Loaded) string {
	t.Helper()
	m := l.Derived
	var out strings.Builder
	writeSection(t, &out, root, "edges", slices.Collect(m.Edges()))
	writeSection(t, &out, root, "accesses", slices.Collect(m.Accesses()))
	writeSection(t, &out, root, "export instances", slices.Collect(m.ExportInstances()))
	writeSection(t, &out, root, "links", slices.Collect(m.Links()))
	writeSection(t, &out, root, "link mappings", slices.Collect(m.LinkMappings()))
	// Principals and dials are answered per instance, written or derived.
	type principal struct{ Instance, User string }
	type dial struct {
		Instance, Name string
		To             resolve.Hop
	}
	var principals []principal
	var dials []dial
	for _, n := range l.Inv.Nodes {
		ids := slices.Collect(func(yield func(string) bool) {
			for p := range l.Resolved.Programs(n) {
				if !yield(p.ID) {
					return
				}
			}
		})
		for _, o := range n.Overrides {
			ids = append(ids, o.ID)
		}
		for _, id := range ids {
			if user, ok := m.Principal(id); ok {
				principals = append(principals, principal{id, user})
			}
			for name, hop := range m.Dials(id) {
				dials = append(dials, dial{id, name, hop})
			}
		}
	}
	writeSection(t, &out, root, "principals", principals)
	writeSection(t, &out, root, "dials", dials)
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
