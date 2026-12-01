package secretstore

import (
	"os/exec"
	"strings"
	"testing"
)

func TestSecretstore_ImportsOnlyConfgenAndPublish(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, dep := range strings.Fields(string(out)) {
		if strings.HasPrefix(dep, "github.com/d0u9/rhumb/") && dep != "github.com/d0u9/rhumb/secretstore" && dep != "github.com/d0u9/rhumb/confgen" && dep != "github.com/d0u9/rhumb/publish" {
			t.Errorf("secretstore depends on %s", dep)
		}
	}
}
