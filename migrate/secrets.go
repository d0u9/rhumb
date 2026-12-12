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
	"time"

	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/publish"
	"github.com/d0u9/rhumb/resolve"
	"github.com/d0u9/rhumb/secretstore"
)

// A rename expands the secret store first. Old files remain valid for rollback.
type migrationSecretCopy struct {
	from            string
	to              string
	digest          [32]byte
	previousModTime time.Time
}

// SecretMove is one secret path a migration implies, where it is before
// and where it is after. From is zero for a path only the new inventory
// implies; To is zero for an old path no new path takes. Renamed says a
// requested rename moves From, whether or not a new path takes it.
type SecretMove struct {
	From, To secretstore.Path
	Renamed  bool
}

// SecretMoves pairs the secrets before implies with those after implies:
// an unchanged path with itself, a renamed one with where the same rename
// apply performs takes it, in before's order, then every path only after
// implies.
func SecretMoves(before, after engine.Loaded, o Options) []SecretMove {
	oldPaths := engine.ImpliedSecrets(before.Derived)
	newPaths := engine.ImpliedSecrets(after.Derived)
	rename := newMigrationSecretRename(before, after, o)
	paired := map[secretstore.Path]bool{}
	var moves []SecretMove
	for _, old := range oldPaths {
		if slices.Contains(newPaths, old) {
			paired[old] = true
			moves = append(moves, SecretMove{From: old, To: old})
			continue
		}
		move := SecretMove{From: old}
		next := rename.path(old)
		move.Renamed = next != old
		if move.Renamed && slices.Contains(newPaths, next) && !paired[next] {
			paired[next] = true
			move.To = next
		}
		moves = append(moves, move)
	}
	for _, next := range newPaths {
		if !paired[next] {
			moves = append(moves, SecretMove{To: next})
		}
	}
	return moves
}

func planMigrationSecretCopies(before, after engine.Loaded, o Options, root string) ([]migrationSecretCopy, error) {
	var copies []migrationSecretCopy
	for _, move := range SecretMoves(before, after, o) {
		switch {
		case move.From == move.To:
			continue
		case move.From == secretstore.Path{}:
			return nil, fmt.Errorf("apply blocked: no old secret maps to %s", move.To)
		case move.To == secretstore.Path{} && !move.Renamed:
			return nil, fmt.Errorf("apply blocked: no explicit instance rename maps secret %s", move.From)
		case move.To == secretstore.Path{}:
			return nil, fmt.Errorf("apply blocked: no unique destination for secret %s", move.From)
		}
		if root == "" {
			return nil, errors.New("apply blocked: no secrets root given")
		}
		from, to := move.From.String(), move.To.String()
		data, err := readMigrationSecret(root, from)
		if err != nil {
			return nil, fmt.Errorf("reading old secret %s: %w", from, err)
		}
		if err := checkMigrationSecretDestination(root, to, data); err != nil {
			return nil, err
		}
		copies = append(copies, migrationSecretCopy{from: from, to: to, digest: sha256.Sum256(data)})
		previous, exists, err := planPreviousSecret(root, from, to)
		if err != nil {
			return nil, err
		}
		if exists {
			copies = append(copies, previous)
		}
	}
	slices.SortFunc(copies, func(a, b migrationSecretCopy) int { return cmp.Compare(a.to, b.to) })
	return copies, nil
}

func planPreviousSecret(root, from, to string) (migrationSecretCopy, bool, error) {
	from += secretstore.PreviousSuffix
	to += secretstore.PreviousSuffix
	info, err := os.Lstat(filepath.Join(root, from))
	if os.IsNotExist(err) {
		if _, destErr := os.Lstat(filepath.Join(root, to)); destErr == nil {
			return migrationSecretCopy{}, false, fmt.Errorf("apply blocked: destination rotation file %s has no source", to)
		} else if !os.IsNotExist(destErr) {
			return migrationSecretCopy{}, false, destErr
		}
		return migrationSecretCopy{}, false, nil
	}
	if err != nil {
		return migrationSecretCopy{}, false, err
	}
	data, err := readMigrationSecret(root, from)
	if err != nil {
		return migrationSecretCopy{}, false, err
	}
	if err := checkMigrationSecretDestination(root, to, data); err != nil {
		return migrationSecretCopy{}, false, err
	}
	return migrationSecretCopy{from: from, to: to, digest: sha256.Sum256(data), previousModTime: info.ModTime()}, true, nil
}

// migrationSecretRename is where each secret of the loaded inventory lives
// after a migration: under its renamed instance, and, for an instance
// principal's account, under its renamed caller's group.
type migrationSecretRename struct {
	node      Rename
	instances map[string]string
	callers   map[secretstore.Path]derive.Access
	after     *resolve.Graph
}

func newMigrationSecretRename(before, after engine.Loaded, o Options) migrationSecretRename {
	r := migrationSecretRename{node: o.Node, instances: map[string]string{}, callers: migrationInstanceCredentials(before.Derived), after: after.Resolved}
	for _, change := range o.Instances {
		r.instances[change.From] = change.To
	}
	return r
}

func (r migrationSecretRename) instance(id string) string {
	return renamedSecretInstance(id, r.node, r.instances)
}

func (r migrationSecretRename) path(old secretstore.Path) secretstore.Path {
	next := old
	next.Instance = r.instance(old.Instance)
	if access, ok := r.callers[old]; ok {
		access.Instance = next.Instance
		access.Principal = derive.InstancePrincipal(r.after, r.instance(access.Principal.ID))
		return engine.AccessPath(access)
	}
	return next
}

// An instance principal's secret is filed under the caller's inventory origin, so it
// follows the caller's rename even when the port it sits at stays put.
func migrationInstanceCredentials(model *derive.Model) map[secretstore.Path]derive.Access {
	callers := map[secretstore.Path]derive.Access{}
	for a := range model.Accesses() {
		p := a.Principal
		if p.Kind == derive.PrincipalInstance {
			callers[engine.AccessPath(a)] = a
		}
	}
	return callers
}

func renamedSecretInstance(id string, node Rename, instances map[string]string) string {
	from, local, _ := strings.Cut(id, inventory.QualifiedSep)
	if node.From == "" || from != node.From {
		return id
	}
	return inventory.QualifiedID(node.To, cmp.Or(instances[local], local))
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
			if err := restorePreviousSecretTime(path, copy); err != nil {
				return err
			}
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
		if err := restorePreviousSecretTime(path, copy); err != nil {
			return err
		}
		readback, err := readMigrationSecret(root, copy.to)
		if err != nil || sha256.Sum256(readback) != copy.digest {
			return fmt.Errorf("verifying copied secret %s: %v", copy.to, err)
		}
	}
	return nil
}

func restorePreviousSecretTime(path string, copy migrationSecretCopy) error {
	if copy.previousModTime.IsZero() {
		return nil
	}
	return os.Chtimes(path, copy.previousModTime, copy.previousModTime)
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
