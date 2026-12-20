package logging

import (
	"os/exec"
	"strings"
	"testing"
)

func TestLoggingHasNoRhumbDependencies(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, dep := range strings.Fields(string(out)) {
		if strings.HasPrefix(dep, "github.com/d0u9/rhumb/") && dep != "github.com/d0u9/rhumb/internal/logging" {
			t.Errorf("logging depends on %s", dep)
		}
	}
}
