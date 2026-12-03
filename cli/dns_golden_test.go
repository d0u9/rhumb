package cli_test

import (
	"bytes"
	"flag"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/d0u9/rhumb/cli"
	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/internal/golden"
)

var update = flag.Bool("update", false, "rewrite dns golden files")

func TestDNSGolden(t *testing.T) {
	expected := map[string][]byte{}
	for name, root := range golden.Roots(t) {
		root = golden.FakeRoot(t, root)
		l, err := engine.Load(root)
		if err != nil {
			expected[filepath.Join(name, "load-error.golden")] = golden.NormalizeRoot(root, []byte(err.Error()+"\n"))
			continue
		}
		if name != "examples" {
			golden.AddContextTemplates(t, root, l.Manifests, l.ServiceDirs)
		}
		for network := range l.Inv.NetworkInfo {
			var out bytes.Buffer
			if err := cli.Call(nil, &out, []string{"dns", network}, nil, cli.Settings{Root: root}); err != nil {
				fmt.Fprintf(&out, "error: %v\n", err)
			}
			expected[name+"-"+network+".golden"] = golden.NormalizeRoot(root, out.Bytes())
		}
	}
	golden.CheckDir(t, filepath.Join("testdata", "dns"), expected, *update)
}
