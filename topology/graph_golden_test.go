package topology_test

import (
	"encoding/json"
	"flag"
	"path/filepath"
	"testing"

	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/internal/golden"
	"github.com/d0u9/rhumb/topology"
)

var update = flag.Bool("update", false, "rewrite graph golden files")

func TestGraphGolden(t *testing.T) {
	expected := map[string][]byte{}
	for name, root := range golden.Roots(t) {
		root = golden.FakeRoot(t, root)
		l, err := engine.Load(root)
		if err != nil {
			expected[filepath.Join(name, "load-error.golden")] = golden.NormalizeRoot(root, []byte(err.Error()+"\n"))
			continue
		}
		data, err := json.MarshalIndent(topology.Build(l.Resolved, l.Derived), "", "  ")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		expected[name+".golden"] = golden.NormalizeRoot(root, append(data, '\n'))
	}
	golden.CheckDir(t, "testdata", expected, *update)
}
