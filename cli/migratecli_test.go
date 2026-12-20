package cli

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/internal/testfixture"
	"github.com/d0u9/rhumb/migrate"
)

func TestMigrateNodePreviewRequiresNamedDirection(t *testing.T) {
	root, secrets := testfixture.BuildExportableRoot(t)
	if err := Call(nil, &bytes.Buffer{}, io.Discard, []string{"migrate", "node", "srv", "srv08"}, nil, Settings{Root: root, Secrets: secrets}); err == nil || !strings.Contains(err.Error(), "--node") {
		t.Fatalf("old positional form error = %v", err)
	}
	if err := Call(nil, &bytes.Buffer{}, io.Discard, []string{"migrate", "node"}, Values{"node": {"from=srv,to=srv08"}, "network": {"to=wan"}}, Settings{Root: root, Secrets: secrets}); err == nil || !strings.Contains(err.Error(), "give from") {
		t.Fatalf("missing network error = %v", err)
	}
}

func TestMigrateRejectsDuplicateNetworkDestination(t *testing.T) {
	err := Call(nil, &bytes.Buffer{}, io.Discard, []string{"migrate", "node"}, Values{
		"node":    {"from=node-1,to=node-2"},
		"network": {"from=network-4,to=network-8", "from=tailnet,to=network-8"},
	}, Settings{Root: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), `network: destination "network-8" given more than once`) {
		t.Fatalf("error = %v", err)
	}
}

func TestMigrationPlanRequiresNamedEndpoints(t *testing.T) {
	plan := func(spec string) (migrate.Options, error) {
		c, _ := Lookup("migrate", "node")
		flags, err := c.Flags(Values{"node": {spec}})
		if err != nil {
			t.Fatal(err)
		}
		return migrationPlan(flags)
	}
	for _, spec := range []string{"srv,srv08", "from=srv", "to=srv08", "from=srv,to=srv08,to=other"} {
		if _, err := plan(spec); err == nil {
			t.Errorf("migrationPlan(--node %q) accepted an incomplete or ambiguous node change", spec)
		}
	}
	o, err := plan("from=srv,to=srv08")
	if err != nil || o.Node.From != "srv" || o.Node.To != "srv08" {
		t.Fatalf("migrationPlan = %+v, %v", o.Node, err)
	}
}
