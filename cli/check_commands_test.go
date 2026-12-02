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
		run   func(io.Reader, io.Writer, []string, map[string]string, Settings) error
		args  []string
		flags map[string]string
	}{
		{"dns", DNS, []string{"internet"}, nil},
		{"reservations", Reservations, []string{"internet"}, nil},
		{"migrate", Migrate, []string{"node"}, map[string]string{"node": "from=host-a,to=host-b"}},
		{"export", Export, []string{"node:host-a"}, map[string]string{"to": "-"}},
		{"secret sync", Secret, []string{"sync"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			err := tc.run(nil, &out, tc.args, tc.flags, Settings{Root: root, Secrets: t.TempDir()})
			if err == nil || !strings.Contains(err.Error(), "docker.yaml") || !strings.Contains(err.Error(), "yaml:") {
				t.Fatalf("error = %v, want the broken docker.yaml diagnostic", err)
			}
			if out.Len() > 0 {
				t.Fatalf("unexpected output: %s", out.String())
			}
		})
	}
}
