package migrate

import (
	"encoding/json"
	"flag"
	"testing"

	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/internal/golden"
)

// The baseline lives outside testdata, which TestMigrateGolden owns whole.
func TestMigrationPublishedEntrances(t *testing.T) {
	roots := golden.Roots(t)
	roots["caller-identity"] = "../derive/testdata/caller-identity"
	expected := map[string][]byte{}
	for name, root := range roots {
		root = golden.FakeRoot(t, root)
		l, err := engine.Load(root)
		if err != nil {
			continue // a root that does not load has no entrances; its own test reports the error.
		}
		reports := map[string][]migrationDNSItem{}
		for _, node := range l.Inv.Nodes {
			var report migrationReport
			migrationDNSReview(&report, l, l, node.ID, node.ID, true, nil)
			reports[node.ID] = report.DNS
		}
		data, err := json.MarshalIndent(reports, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		expected[name+".golden"] = append(data, '\n')
	}
	golden.CheckDir(t, "entrance-testdata", expected, flag.Lookup("update").Value.String() == "true")
}
