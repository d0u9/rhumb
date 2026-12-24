package secretstore

import (
	"os/exec"
	"strings"
	"testing"
)

func TestSecretstore_ImportsOnlyConfgenPublishAndDiag(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, dep := range strings.Fields(string(out)) {
		if strings.HasPrefix(dep, "github.com/d0u9/rhumb/") && dep != "github.com/d0u9/rhumb/internal/logging" && dep != "github.com/d0u9/rhumb/internal/hostprogram" && dep != "github.com/d0u9/rhumb/internal/limits" && dep != "github.com/d0u9/rhumb/internal/platform" && dep != "github.com/d0u9/rhumb/internal/privilege" && dep != "github.com/d0u9/rhumb/internal/runmode" && dep != "github.com/d0u9/rhumb/internal/schedule" && dep != "github.com/d0u9/rhumb/internal/argv" && dep != "github.com/d0u9/rhumb/internal/relpath" && dep != "github.com/d0u9/rhumb/internal/releaseasset" && dep != "github.com/d0u9/rhumb/secretstore" && dep != "github.com/d0u9/rhumb/confgen" && dep != "github.com/d0u9/rhumb/publish" && dep != "github.com/d0u9/rhumb/diag" {
			t.Errorf("secretstore depends on %s", dep)
		}
	}
}
