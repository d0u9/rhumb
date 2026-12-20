package cli

import (
	"bytes"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/internal/testfixture"
)

func TestCommandsRejectBrokenServiceFiles(t *testing.T) {
	root := t.TempDir()
	testfixture.WriteFile(t, filepath.Join(root, "networks.yaml"), "networks: [{name: internet}]\nuniversal: internet\n")
	testfixture.WriteFile(t, filepath.Join(root, "nodes/host-a.yaml"), checkNode)
	testfixture.WriteFile(t, filepath.Join(root, "services/example-app/confgen.yaml"), checkService)
	testfixture.WriteFile(t, filepath.Join(root, "services/example-app/docker.yaml"), "[")
	for _, tc := range []struct {
		name  string
		args  []string
		flags Values
	}{
		{"dns", []string{"dns", "internet"}, nil},
		{"reservations", []string{"reservations", "internet"}, nil},
		{"migrate", []string{"migrate", "node"}, Values{"node": {"from=host-a,to=host-b"}}},
		{"export", []string{"export", "node:host-a"}, Values{"to": {"-"}}},
		{"secret sync", []string{"secret", "sync"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			err := Call(nil, &out, io.Discard, tc.args, tc.flags, Settings{Root: root, Secrets: t.TempDir()})
			if err == nil || !strings.Contains(err.Error(), "docker.yaml") || !strings.Contains(err.Error(), "yaml:") {
				t.Fatalf("error = %v, want the broken docker.yaml diagnostic", err)
			}
			if out.Len() > 0 {
				t.Fatalf("unexpected output: %s", out.String())
			}
		})
	}
}
