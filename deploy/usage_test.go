package deploy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCtl_ContainerStatusShowsUsage(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "app")
	b := buildChangesBundle(t, dir, "", "")
	bin := t.TempDir()
	writeGoldenInput(t, filepath.Join(bin, "docker"), []byte(dockerRuns+"case $1 in stats) echo usage of $3 ;; inspect) echo \"limits of $4: $3\" ;; esac\n"), 0o755)
	env := []string{"COMPOSE=" + fakeCompose(t, filepath.Dir(dir)), "PATH=" + bin + ":" + os.Getenv("PATH")}
	// Without a container there is nothing to show.
	if out, err := ctlRun(t, b, env, "status"); err != nil || strings.Contains(out, "usage") {
		t.Fatalf("not running: %v\n%s", err, out)
	}
	writeGoldenInput(t, filepath.Join(filepath.Dir(dir), "container"), nil, 0o600)
	if out, err := ctlRun(t, b, env, "status"); err != nil || !strings.Contains(out, "usage of id\nlimits of id: {{.Name}}: RestartCount={{.RestartCount}}") {
		t.Errorf("%v\n%s", err, out)
	}
}
