package engine

import "github.com/d0u9/rhumb/secretstore"

// SecretSource provides the credentials and self values for a render.
type SecretSource interface {
	Value(p secretstore.Path) (string, error)
	Previous(p secretstore.Path) (value string, ok bool, err error)
	Self(instance string) (map[string]any, error)
}

// SecretsAt opens a directory-backed source. An empty directory means
// rendering without secret values.
func SecretsAt(dir string) SecretSource {
	if dir == "" {
		return nil
	}
	return secretstore.Dir(dir)
}
