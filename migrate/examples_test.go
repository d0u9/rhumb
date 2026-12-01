package migrate

import (
	"path/filepath"
	"testing"

	"github.com/d0u9/rhumb/engine"
)

func examplesRoot(t *testing.T) (string, string) {
	t.Helper()
	root := filepath.Join("..", "examples", "conf")
	l, err := engine.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	secrets := t.TempDir()
	if err := engine.GenerateSecrets(secrets, engine.ImpliedSecrets(l.Inv, l.Manifests, l.Derived), l.Resolved, l.Manifests); err != nil {
		t.Fatal(err)
	}
	return root, secrets
}
