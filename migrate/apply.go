package migrate

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/publish"
	"github.com/d0u9/rhumb/resolve"
	"github.com/d0u9/rhumb/validate"
)

// Apply previews, confirms and revalidates a plan before replacing local files.
func Apply(out io.Writer, o Options) error {
	o, err := normalizeOptions(o)
	if err != nil {
		return err
	}
	root := o.Root
	if root == "" {
		return errors.New("no generator root given")
	}

	already, err := migrationAlreadyApplied(root, o)
	if err != nil {
		return err
	}
	if already {
		fmt.Fprintln(out, "Requested migration target state is already present; no files changed.")
		return nil
	}
	inputs, err := migrationInputDigests(root)
	if err != nil {
		return err
	}
	if expected := o.ExpectedInputs; expected != "" && expected != migrationDigest(inputs) {
		return errors.New("migration plan is stale: inventory or service files changed after preview")
	}
	preview, err := runMigrationPlan(o)
	if err != nil {
		return err
	}
	if err := checkMigrationInputDigests(root, inputs); err != nil {
		return err
	}
	edits, err := buildMigrationEdits(root, preview.before, preview.after, preview.changes, preview.routes)
	if err != nil {
		return err
	}
	secretCopies, err := planMigrationSecretCopies(preview.before, preview.after, o, o.Secrets)
	if err != nil {
		return err
	}
	if _, err := out.Write(preview.report.Bytes()); err != nil {
		return err
	}
	if len(edits) == 0 && len(secretCopies) == 0 {
		fmt.Fprintln(out, "No local inventory edits are needed.")
		return nil
	}
	if approved, err := confirmMigration(out, o, edits, secretCopies); err != nil || !approved {
		return err
	}
	if err := checkMigrationInputDigests(root, inputs); err != nil {
		return err
	}
	after, verifiedCopies, err := recheckMigration(o, inputs, preview, edits, secretCopies)
	if err != nil {
		return err
	}
	return writeMigration(out, o, edits, after, verifiedCopies)
}

// migrationRun is one pass of plan: its report and the inventories and
// reference rewrites it was built from.
type migrationRun struct {
	report        bytes.Buffer
	before, after engine.Loaded
	changes       []resolve.Change
	// routes is every route's final name, scoped routes of a renamed node
	// included.
	routes []Rename
}

func runMigrationPlan(o Options) (*migrationRun, error) {
	run := &migrationRun{}
	err := plan(&run.report, o, true, func(old, next engine.Loaded, edit plannedEdit) bool {
		run.before, run.after, run.changes, run.routes = old, next, edit.changes, edit.routes
		return false
	})
	if err != nil {
		return nil, err
	}
	return run, nil
}

// StorageReminder describes the scope of confirmation in CLI and TUI.
const StorageReminder = "Check external storage. Apply moves no runtime data."

// confirmMigration lists what applying writes and asks. A decline is
// reported here and returns false with no error.
func confirmMigration(out io.Writer, o Options, edits []migrationEdit, secretCopies []migrationSecretCopy) (bool, error) {
	if len(secretCopies) != 0 {
		fmt.Fprintln(out, "Secret copies to create (old files stay for rollback):")
		for _, copy := range secretCopies {
			fmt.Fprintf(out, "  %s -> %s\n", copy.from, copy.to)
		}
	}
	fmt.Fprintln(out, "Local inventory files to replace:")
	for _, edit := range edits {
		fmt.Fprintln(out, "  "+edit.path)
	}
	if o.Confirm == nil {
		fmt.Fprintln(out, "Migration cancelled; no files changed.")
		return false, nil
	}
	fmt.Fprintln(out, StorageReminder)
	approved, err := o.Confirm("Apply these local inventory edits? [y/N] ")
	if err != nil {
		return false, err
	}
	if !approved {
		fmt.Fprintln(out, "Migration cancelled; no files changed.")
	}
	return approved, nil
}

// recheckMigration rebuilds the plan after approval, before the first
// write: the preview, each replacement and each secret copy must still
// describe the same inventory and service files.
func recheckMigration(o Options, inputs map[string][32]byte, preview *migrationRun, edits []migrationEdit, secretCopies []migrationSecretCopy) (engine.Loaded, []migrationSecretCopy, error) {
	rebuilt, err := runMigrationPlan(o)
	if err != nil {
		return engine.Loaded{}, nil, err
	}
	if !bytes.Equal(preview.report.Bytes(), rebuilt.report.Bytes()) {
		return engine.Loaded{}, nil, errors.New("migration plan is stale: preview changed before apply")
	}
	rebuiltEdits, err := buildMigrationEdits(o.Root, rebuilt.before, rebuilt.after, rebuilt.changes, rebuilt.routes)
	if err != nil {
		return engine.Loaded{}, nil, err
	}
	if !reflect.DeepEqual(edits, rebuiltEdits) {
		return engine.Loaded{}, nil, errors.New("migration plan is stale: replacement files changed before apply")
	}
	if err := checkMigrationInputDigests(o.Root, inputs); err != nil {
		return engine.Loaded{}, nil, err
	}
	verifiedCopies, err := planMigrationSecretCopies(rebuilt.before, rebuilt.after, o, o.Secrets)
	if err != nil {
		return engine.Loaded{}, nil, err
	}
	if !sameMigrationSecretCopies(secretCopies, verifiedCopies) {
		return engine.Loaded{}, nil, errors.New("migration plan is stale: secret copies changed before apply")
	}
	return rebuilt.after, verifiedCopies, nil
}

// writeMigration copies secrets, then replaces the inventory files.
func writeMigration(out io.Writer, o Options, edits []migrationEdit, after engine.Loaded, secretCopies []migrationSecretCopy) error {
	if err := applyMigrationSecretCopies(o.Secrets, secretCopies); err != nil {
		return err
	}
	backupDir, err := applyMigrationEdits(o.Root, edits, after, os.Rename)
	if err != nil {
		if len(secretCopies) != 0 {
			return fmt.Errorf("%w; verified secret copies remain for retry, old secrets remain untouched", err)
		}
		if backupDir != "" && !strings.Contains(err.Error(), backupDir) {
			return fmt.Errorf("%w; backup directory: %s", err, backupDir)
		}
		return err
	}
	if len(secretCopies) != 0 {
		fmt.Fprintf(out, "Verified %d new secret path(s); old secrets retained for rollback.\n", len(secretCopies))
	}
	fmt.Fprintf(out, "Applied %d local inventory file(s). Exact originals: %s\n", len(edits), backupDir)
	fmt.Fprintln(out, "Run rhumb check; retained old secret paths will appear as orphaned until retired after cutover. Investigate every other problem. Then export and install affected targets, and verify DNS and routes from the relevant networks.")
	return nil
}

func migrationInputDigests(root string) (map[string][32]byte, error) {
	paths := map[string]bool{}
	for _, name := range inventory.TableFiles {
		paths[name] = true
	}
	for _, subtree := range []string{"nodes", "services"} {
		err := filepath.WalkDir(filepath.Join(root, subtree), func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() {
				return nil
			}
			if !entry.Type().IsRegular() {
				return fmt.Errorf("migration input %s is not a regular file", path)
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			paths[rel] = true
			return nil
		})
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	}
	digests := map[string][32]byte{}
	for path := range paths {
		data, err := os.ReadFile(filepath.Join(root, path))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		digests[path] = sha256.Sum256(data)
	}
	return digests, nil
}

// InputDigest binds an embedding UI's reviewed report to its inputs.
func InputDigest(root string) (string, error) {
	inputs, err := migrationInputDigests(root)
	if err != nil {
		return "", err
	}
	return migrationDigest(inputs), nil
}

func migrationDigest(inputs map[string][32]byte) string {
	data, _ := json.Marshal(inputs) // String keys and byte arrays always encode.
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func checkMigrationInputDigests(root string, expected map[string][32]byte) error {
	current, err := migrationInputDigests(root)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(expected, current) {
		return errors.New("migration plan is stale: inventory or service files changed before apply")
	}
	return nil
}

func applyMigrationEdits(root string, edits []migrationEdit, expected engine.Loaded, replace func(string, string) error) (string, error) {
	if len(edits) == 0 {
		return "", nil
	}
	if err := validateStagedMigration(root, edits, expected); err != nil {
		return "", err
	}
	for _, edit := range edits {
		if err := checkMigrationEdit(root, edit); err != nil {
			return "", err
		}
	}
	backupDir, err := os.MkdirTemp(root, ".rhumb-migration-backup-")
	if err != nil {
		return "", err
	}
	staged := map[string]string{}
	defer func() {
		for _, path := range staged {
			_ = os.Remove(path)
		}
	}()
	if err := stageMigrationEdits(root, backupDir, edits, staged); err != nil {
		return backupDir, err
	}
	a := &migrationApply{root: root, backupDir: backupDir}
	for _, edit := range edits {
		if err := a.replaceEdit(edit, staged[edit.path], replace); err != nil {
			return a.rollback(err)
		}
		delete(staged, edit.path)
	}
	if err := verifyAppliedMigration(root, expected); err != nil {
		return a.rollback(err)
	}
	return backupDir, nil
}

// stageMigrationEdits backs up each original under backupDir and writes
// each replacement to a synced temporary file beside it, recorded in
// staged by edit path.
func stageMigrationEdits(root, backupDir string, edits []migrationEdit, staged map[string]string) error {
	for _, edit := range edits {
		backup := filepath.Join(backupDir, edit.path)
		if err := publish.Create(backup, edit.original, edit.mode, 0o700); err != nil {
			return fmt.Errorf("backing up %s: %w", edit.path, err)
		}
		if edit.moveTo != "" && filepath.Dir(edit.moveTo) != filepath.Dir(edit.path) {
			continue // The destination is published exclusively by publish.Create.
		}
		original := filepath.Join(root, edit.path)
		temp, err := os.CreateTemp(filepath.Dir(original), ".rhumb-migration-*.tmp")
		if err != nil {
			return err
		}
		staged[edit.path] = temp.Name()
		if err := temp.Chmod(edit.mode); err != nil {
			_ = temp.Close()
			return err
		}
		if _, err := temp.Write(edit.replaced); err != nil {
			_ = temp.Close()
			return err
		}
		if err := temp.Sync(); err != nil {
			_ = temp.Close()
			return err
		}
		if err := temp.Close(); err != nil {
			return err
		}
	}
	return nil
}

// migrationApply tracks the edits already in place, so a failure restores
// them from the backup in reverse order.
type migrationApply struct {
	root, backupDir string
	applied         []migrationEdit
}

// replaceEdit puts one staged replacement in place, moving the file when
// the edit renames it.
func (a *migrationApply) replaceEdit(edit migrationEdit, staged string, replace func(string, string) error) error {
	if err := checkMigrationEdit(a.root, edit); err != nil {
		return err
	}
	dest := edit.path
	if edit.moveTo != "" {
		dest = edit.moveTo
		if _, err := os.Lstat(filepath.Join(a.root, dest)); err == nil {
			return fmt.Errorf("moving %s: %s already exists", edit.path, dest)
		}
	}
	if filepath.Dir(dest) != filepath.Dir(edit.path) {
		if err := publish.Create(filepath.Join(a.root, dest), edit.replaced, edit.mode, 0o700); err != nil {
			return fmt.Errorf("moving %s: %w", edit.path, err)
		}
	} else if err := replace(staged, filepath.Join(a.root, dest)); err != nil {
		return fmt.Errorf("replacing %s: %w", edit.path, err)
	}
	a.applied = append(a.applied, edit)
	if edit.moveTo != "" {
		if err := os.Remove(filepath.Join(a.root, edit.path)); err != nil {
			return fmt.Errorf("removing %s after moving it: %w", edit.path, err)
		}
	}
	return nil
}

func (a *migrationApply) rollback(cause error) (string, error) {
	var failures []string
	for i := len(a.applied) - 1; i >= 0; i-- {
		edit := a.applied[i]
		backup := filepath.Join(a.backupDir, edit.path)
		if edit.moveTo != "" {
			_ = os.Remove(filepath.Join(a.root, edit.moveTo))
		}
		if err := os.Rename(backup, filepath.Join(a.root, edit.path)); err != nil {
			failures = append(failures, edit.path+": "+err.Error())
		}
	}
	if len(failures) != 0 {
		return a.backupDir, fmt.Errorf("%w; restore failed for %s; backups remain at %s", cause, strings.Join(failures, "; "), a.backupDir)
	}
	return a.backupDir, fmt.Errorf("%w; changed inventory files were restored from %s", cause, a.backupDir)
}

// verifyAppliedMigration loads what was written and requires it to check
// clean and equal the validated plan.
func verifyAppliedMigration(root string, expected engine.Loaded) error {
	actual, err := engine.Load(root)
	if err != nil {
		return fmt.Errorf("loading applied inventory: %w", err)
	}
	if issues := validate.Check(engine.CheckInput(actual)); len(issues) != 0 {
		return fmt.Errorf("applied inventory has %d validation problems: %s", len(issues), issues[0].Message)
	}
	if !migrationInventoryEqual(actual.Inv, expected.Inv) {
		return errors.New("applied inventory differs from the validated plan")
	}
	return nil
}

func migrationUserReferencesEqual(actual, expected map[string]inventory.User) bool {
	if len(actual) != len(expected) {
		return false
	}
	for name, desired := range expected {
		user, ok := actual[name]
		if !ok || !slices.Equal(user.Access, desired.Access) || len(user.Credentials) != len(desired.Credentials) {
			return false
		}
		for credentialName, desiredCredential := range desired.Credentials {
			credential, ok := user.Credentials[credentialName]
			if !ok || !slices.Equal(credential.Access, desiredCredential.Access) || !slices.Equal(credential.Reaches, desiredCredential.Reaches) {
				return false
			}
		}
	}
	return true
}

func checkMigrationEdit(root string, edit migrationEdit) error {
	path := filepath.Join(root, edit.path)
	info, err := os.Lstat(path)

	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != edit.mode {
		return fmt.Errorf("migration plan is stale at %s: type or permissions changed", edit.path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(data, edit.original) {
		return fmt.Errorf("migration plan is stale at %s: file changed", edit.path)
	}
	return nil
}

func migrationAlreadyApplied(root string, o Options) (bool, error) {
	oldID, newID := o.Node.From, o.Node.To
	if o.changesNothing() {
		return false, nil
	}
	l, err := engine.Load(root)
	if err != nil {
		return false, err
	}
	if issues := validate.Check(engine.CheckInput(l)); len(issues) != 0 {
		return false, fmt.Errorf("current inventory has %d validation problems: %s", len(issues), issues[0].Message)
	}
	_, oldPresent := l.Resolved.Node(oldID, resolve.IncludeBroken)
	node, newPresent := l.Resolved.Node(newID, resolve.IncludeBroken)
	if !newPresent || oldID != newID && oldPresent {
		return false, nil
	}
	return hostChangesApplied(l, node, o.Hosts, o.Networks) &&
		networkChangesApplied(l, node, o.Networks) &&
		instanceChangesApplied(l, node, o.Instances) &&
		routeChangesApplied(l, o) &&
		publishedChangesApplied(l, node, o.Published, o.Instances), nil
}

func hostChangesApplied(l engine.Loaded, node inventory.Node, hostChanges []HostChange, networks []Rename) bool {
	if len(hostChanges) != 0 && node.Host == "" {
		return false
	}
	for _, c := range hostChanges {
		for _, change := range networks {
			if c.Network == change.From {
				c.Network = change.To
			}
		}
		value, err := HostValue(l.Inv.Hosts[node.Host], c)
		if err != nil {
			// Missing target fields mean the plan still needs its normal validation.
			return false
		}
		if value != c.storedTo() {
			return false
		}
	}
	return true
}

func networkChangesApplied(l engine.Loaded, node inventory.Node, networks []Rename) bool {
	for _, change := range networks {
		name := cmp.Or(change.To, change.From)
		if !migrationNodeNetworks(l.Inv, node)[name] && !slices.Contains(node.ContainerNames(), name) {
			return false
		}
		if change.From != name && (slices.Contains(l.Inv.Networks, change.From) || slices.Contains(node.ContainerNames(), change.From)) {
			return false
		}
	}
	return true
}

func instanceChangesApplied(l engine.Loaded, node inventory.Node, instances []Rename) bool {
	for _, change := range instances {
		if migrationHasInstance(l.Resolved, node.ID, change.From) || !migrationHasInstance(l.Resolved, node.ID, change.To) {
			return false
		}
	}
	return true
}

func routeChangesApplied(l engine.Loaded, o Options) bool {
	scopeRenames := o.scopeRenames()
	for _, change := range o.Routes {
		if _, old := l.Inv.Routes[change.From]; old {
			return false
		}
		if _, present := l.Inv.Routes[routeDestination(change.From, change.To, scopeRenames)]; !present {
			return false
		}
	}
	return true
}

func publishedChangesApplied(l engine.Loaded, node inventory.Node, published []PublishedChange, instances []Rename) bool {
	instanceNames := map[string]string{}
	for _, change := range instances {
		instanceNames[change.From] = change.To
	}
	for _, change := range published {
		instanceID := cmp.Or(instanceNames[change.Instance], change.Instance)
		if !migrationPublishedApplied(l.Resolved, inventory.QualifiedID(node.ID, instanceID), change) {
			return false
		}
	}
	return true
}

func migrationPublishedApplied(g *resolve.Graph, id string, change PublishedChange) bool {
	if i, _, ok := g.Instance(id, resolve.IncludeBroken); ok {
		return publishedChangeApplied(i.Ports[change.Port], change)
	}
	if o, _, ok := g.Override(id, resolve.IncludeBroken); ok {
		return publishedChangeApplied(o.Ports[change.Port], change)
	}
	if p, _, ok := g.Process(id, resolve.IncludeBroken); ok {
		return publishedChangeApplied(p.Ports[change.Port], change)
	}
	return false
}

func publishedChangeApplied(port inventory.Port, change PublishedChange) bool {
	if change.From == "" {
		return port.Published == change.To
	}
	return slices.Contains(port.Names, change.To) &&
		(change.From == change.To || !slices.Contains(port.Names, change.From))
}
