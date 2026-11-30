package migrate

import (
	"os/exec"
	"strings"
	"testing"
)

func TestMigrateDoesNotImportCLI(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, dep := range strings.Fields(string(out)) {
		if dep == "github.com/d0u9/rhumb/cli" {
			t.Errorf("migrate depends on %s", dep)
		}
	}
}
