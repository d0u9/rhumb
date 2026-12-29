package secretstore

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/publish"
)

// generator makes a fresh value of one kind.
type generator func(confgen.Secret) (string, error)

// generators has one entry for every kind whose confgen.Secret is Generated.
var generators = map[string]generator{
	confgen.KindPrintable: generatePrintable,
	confgen.KindBase64:    generateBase64,
	confgen.KindUUID:      generateUUID,
}

// Generate writes a fresh value for every path whose shape callback returns
// true, of the kind that shape names. It skips paths whose callback returns false and never overwrites a file.
func Generate(root string, missing []Path, shape func(Path) (confgen.Secret, bool)) error {
	if err := PathConflicts(missing); err != nil {
		return err
	}
	for _, p := range missing {
		spec, generated := shape(p)
		if !generated {
			// The caller leaves this path for external provisioning.
			continue
		}
		full := filepath.Join(root, p.String())
		value, err := generateValue(spec)
		if err != nil {
			return err
		}
		if err := publish.Create(full, []byte(value), 0o600, 0o700); err != nil {
			if errors.Is(err, publish.ErrExists) {
				return fmt.Errorf("secretstore: %s already exists, refusing to overwrite", full)
			}
			return fmt.Errorf("secretstore: writing %s: %w", full, err)
		}
	}
	return nil
}

func generateValue(secret confgen.Secret) (string, error) {
	generate, ok := generators[secret.KindName()]
	if !ok {
		return "", fmt.Errorf("secretstore: nothing generates a secret of kind %q", secret.Kind)
	}
	value, err := generate(secret)
	if err != nil {
		return "", fmt.Errorf("secretstore: generating a value: %w", err)
	}
	return value, nil
}
