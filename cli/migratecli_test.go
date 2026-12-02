package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/internal/testfixture"
)

func TestMigrateNodePreviewRequiresNamedDirection(t *testing.T) {
	root, secrets := testfixture.BuildExportableRoot(t)
	if err := Migrate(nil, &bytes.Buffer{}, []string{"node", "srv", "srv08"}, nil, Settings{Root: root, Secrets: secrets}); err == nil || !strings.Contains(err.Error(), "--node") {
		t.Fatalf("old positional form error = %v", err)
	}
	if err := Migrate(nil, &bytes.Buffer{}, []string{"node"}, map[string]string{"node": "from=srv,to=srv08", "network": `["to=wan"]`}, Settings{Root: root, Secrets: secrets}); err == nil || !strings.Contains(err.Error(), "give from") {
		t.Fatalf("missing network error = %v", err)
	}
}

func TestMigrateRejectsDuplicateNetworkDestination(t *testing.T) {
	err := Migrate(nil, &bytes.Buffer{}, []string{"node"}, map[string]string{
		"node":    "from=node-1,to=node-2",
		"network": `["from=network-4,to=network-8","from=tailnet,to=network-8"]`,
	}, Settings{Root: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), `network: destination "network-8" given more than once`) {
		t.Fatalf("error = %v", err)
	}
}

func TestParseNodeChangeRequiresNamedEndpoints(t *testing.T) {
	for _, spec := range []string{"srv,srv08", "from=srv", "to=srv08", "from=srv,to=srv08,to=other"} {
		if _, _, err := parseNodeChange(spec); err == nil {
			t.Errorf("parseNodeChange(%q) accepted an incomplete or ambiguous node change", spec)
		}
	}
	from, to, err := parseNodeChange("from=srv,to=srv08")
	if err != nil || from != "srv" || to != "srv08" {
		t.Fatalf("parseNodeChange = %q, %q, %v", from, to, err)
	}
}
