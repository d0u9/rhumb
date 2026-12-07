package argv

import (
	"os/exec"
	"strings"
	"testing"
)

func TestArgvHasNoRhumbDependencies(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, dep := range strings.Fields(string(out)) {
		if strings.HasPrefix(dep, "github.com/d0u9/rhumb/") && dep != "github.com/d0u9/rhumb/internal/argv" {
			t.Errorf("argument codec depends on %s", dep)
		}
	}
}
