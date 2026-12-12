package relpath

import (
	"os/exec"
	"strings"
	"testing"
)

func TestRelpathHasNoRhumbDependencies(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, dep := range strings.Fields(string(out)) {
		if strings.HasPrefix(dep, "github.com/d0u9/rhumb/") && dep != "github.com/d0u9/rhumb/internal/relpath" {
			t.Errorf("path primitive depends on %s", dep)
		}
	}
}
