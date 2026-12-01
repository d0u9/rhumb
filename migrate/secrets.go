package migrate

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/publish"
	"github.com/d0u9/rhumb/secretstore"
)

// A rename expands the secret store first. Old files remain valid for rollback.
type migrationSecretCopy struct {
	from   string
	to     string
	digest [32]byte
}

func planMigrationSecretCopies(before, after engine.Loaded, o Options, root string) ([]migrationSecretCopy, error) {
	oldPaths := engine.ImpliedSecrets(before.Inv, before.Manifests, before.Derived)
	newPaths := engine.ImpliedSecrets(after.Inv, after.Manifests, after.Derived)
	oldSet, newSet := map[secretstore.Path]bool{}, map[secretstore.Path]bool{}
	for _, path := range oldPaths {
		oldSet[path] = true
	}
	for _, path := range newPaths {
		newSet[path] = true
	}
	renames := map[string]string{}
	for _, change := range o.Instances {
		renames[change.From] = change.To
	}
	callers := migrationInstanceCredentials(before.Derived)
	var copies []migrationSecretCopy
	paired := map[secretstore.Path]bool{}
	for _, old := range oldPaths {
		if newSet[old] {
			continue
		}
		next := old
		next.Instance = renamedSecretInstance(old.Instance, o.Node, renames)
		if caller := callers[old]; caller != "" {
			next.Group = inventory.FlatID(renamedSecretInstance(caller, o.Node, renames))
		}
		if next == old {
			return nil, fmt.Errorf("apply blocked: no explicit instance rename maps secret %s", old)
		}
		if !newSet[next] || paired[next] {
			return nil, fmt.Errorf("apply blocked: no unique destination for secret %s", old)
		}
		paired[next] = true
		if root == "" {
			return nil, errors.New("apply blocked: no secrets root given")
		}
		from, to := old.String(), next.String()
		data, err := readMigrationSecret(root, from)
		if err != nil {
			return nil, fmt.Errorf("reading old secret %s: %w", from, err)
		}
		if err := checkMigrationSecretDestination(root, to, data); err != nil {
			return nil, err
		}
		copies = append(copies, migrationSecretCopy{from: from, to: to, digest: sha256.Sum256(data)})
	}
	for _, next := range newPaths {
		if !oldSet[next] && !paired[next] {
			return nil, fmt.Errorf("apply blocked: no old secret maps to %s", next)
		}
	}
	slices.SortFunc(copies, func(a, b migrationSecretCopy) int { return cmp.Compare(a.to, b.to) })
	return copies, nil
}

// An instance principal's secret is filed under the caller's flat ID, so it
// follows the caller's rename even when the port it sits at stays put.
func migrationInstanceCredentials(model *derive.Model) map[secretstore.Path]string {
	callers := map[secretstore.Path]string{}
	for a := range model.Accesses() {
		p := a.Principal
		if p.Kind == derive.PrincipalInstance {
			callers[engine.AccessPath(a)] = p.ID
		}
	}
	return callers
}

func renamedSecretInstance(id string, node Rename, instances map[string]string) string {
	from, local, _ := strings.Cut(id, inventory.QualifiedSep)
	if node.From == "" || from != node.From {
		return id
	}
	return node.To + inventory.QualifiedSep + cmp.Or(instances[local], local)
}

func sameMigrationSecretCopies(a, b []migrationSecretCopy) bool { return slices.Equal(a, b) }

func readMigrationSecret(root, rel string) ([]byte, error) {
	if !filepath.IsLocal(rel) {
		return nil, fmt.Errorf("unsafe secret path %q", rel)
	}
	path := filepath.Join(root, rel)
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", rel)
	}
	return os.ReadFile(path)
}

func checkMigrationSecretDestination(root, rel string, source []byte) error {
	if !filepath.IsLocal(rel) {
		return fmt.Errorf("unsafe secret path %q", rel)
	}
	path := filepath.Join(root, rel)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("secret destination %s is not a regular file", rel)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(data, source) {
		return fmt.Errorf("secret destination %s already exists with different content", rel)
	}
	return nil
}

func applyMigrationSecretCopies(root string, copies []migrationSecretCopy) error {
	for _, copy := range copies {
		data, err := readMigrationSecret(root, copy.from)
		if err != nil {
			return fmt.Errorf("reading old secret %s: %w", copy.from, err)
		}
		if sha256.Sum256(data) != copy.digest {
			return fmt.Errorf("migration plan is stale: secret %s changed", copy.from)
		}
		if err := checkMigrationSecretDestination(root, copy.to, data); err != nil {
			return err
		}
		path := filepath.Join(root, copy.to)
		if _, err := os.Lstat(path); err == nil {
			continue // Already copied and verified by checkMigrationSecretDestination.
		} else if !os.IsNotExist(err) {
			return err
		}
		if err := makeMigrationSecretParents(root, filepath.Dir(copy.to)); err != nil {
			return err
		}
		// Published whole or not at all: a crash leaves no truncated secret
		// at the destination for a later run to take as already copied.
		if err := publish.Create(path, data, 0o600, 0o700); err != nil {
			return fmt.Errorf("copying secret %s: %w", copy.to, err)
		}
		readback, err := readMigrationSecret(root, copy.to)
		if err != nil || sha256.Sum256(readback) != copy.digest {
			return fmt.Errorf("verifying copied secret %s: %v", copy.to, err)
		}
	}
	return nil
}

func makeMigrationSecretParents(root, rel string) error {
	if !filepath.IsLocal(rel) {
		return fmt.Errorf("unsafe secret directory %q", rel)
	}
	current := root
	for _, part := range strings.Split(rel, string(os.PathSeparator)) {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if os.IsNotExist(err) {
			if err := os.Mkdir(current, 0o700); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("secret directory %s is not a real directory", current)
		}
	}
	return nil
}
