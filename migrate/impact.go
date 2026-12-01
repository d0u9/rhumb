package migrate

import (
	"bytes"
	"cmp"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/secretstore"
	"github.com/d0u9/rhumb/target"
)

type migrationTargetWork struct {
	Target  target.Target
	Present bool
	Unknown bool
	Files   []engine.File
}

// migrationSecretSource reads a renamed node's secrets under the old ID
// until apply moves them.
type migrationSecretSource struct {
	source       engine.SecretSource
	oldID, newID string
}

func (s migrationSecretSource) Value(p secretstore.Path) (string, error) {
	p.Instance = s.storedInstance(p.Instance)
	return s.source.Value(p)
}

func (s migrationSecretSource) Previous(p secretstore.Path) (string, bool, error) {
	p.Instance = s.storedInstance(p.Instance)
	return s.source.Previous(p)
}

func (s migrationSecretSource) Self(instance string) (map[string]any, error) {
	return s.source.Self(s.storedInstance(instance))
}

func (s migrationSecretSource) storedInstance(id string) string {
	if rest, ok := strings.CutPrefix(id, s.newID+inventory.QualifiedSep); s.oldID != s.newID && ok {
		return s.oldID + inventory.QualifiedSep + rest
	}
	return id
}

// compareMigrationTargets uses the export renderer on each side. A failed
// render is reported as unknown, never mistaken for an unchanged target.
func compareMigrationTargets(rep *migrationReport, before, after engine.Loaded, root, secrets, oldID, newID string) []migrationTargetWork {
	oldTargets := migrationTargets(before, oldID, newID)
	newTargets := migrationTargets(after, newID, newID)
	keys := slices.Sorted(maps.Keys(oldTargets))
	for key := range newTargets {
		if _, ok := oldTargets[key]; !ok {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	source := engine.SecretsAt(secrets)
	c := migrationTargetComparison{
		old:           engine.Renderer{Data: before, RootPath: root, Secrets: source},
		new:           engine.Renderer{Data: after, RootPath: root, Secrets: source},
		secretProblem: missingMigrationSecret(before, after, secrets),
	}
	if source != nil {
		c.new.Secrets = migrationSecretSource{source: source, oldID: oldID, newID: newID}
	}
	workDetails := []migrationTargetWork{}
	for _, key := range keys {
		old, hadOld := oldTargets[key]
		newTarget, hasNew := newTargets[key]
		if change, work, ok := c.compare(old, hadOld, newTarget, hasNew); ok {
			rep.Targets = append(rep.Targets, change)
			workDetails = append(workDetails, work)
		}
	}
	slices.SortStableFunc(rep.Targets, func(a, b migrationTargetChange) int { return cmp.Compare(a.Owner, b.Owner) })
	return workDetails
}

// migrationTargets keys a side's targets so the same target matches across
// a node rename.
func migrationTargets(l engine.Loaded, fromID, toID string) map[string]target.Target {
	out := map[string]target.Target{}
	for _, t := range target.List(l.Resolved, l.Derived) {
		out[migrationTargetKey(t, fromID, toID)] = t
	}
	return out
}

// migrationTargetComparison renders one target on each side of a migration.
type migrationTargetComparison struct {
	old, new      engine.Renderer
	secretProblem string
}

// compare reports what changes for one target, and false when nothing
// does.
func (c migrationTargetComparison) compare(old target.Target, hadOld bool, newTarget target.Target, hasNew bool) (migrationTargetChange, migrationTargetWork, bool) {
	item := newTarget
	if !hasNew {
		item = old
	}
	change := migrationTargetChange{Owner: cmp.Or(item.Node, item.User), Label: item.Service + "/" + inventory.LocalName(item.Instance)}
	unknown := migrationTargetWork{Target: item, Present: hasNew, Unknown: true}
	if c.secretProblem != "" {
		change.Unknown = c.secretProblem
		return change, unknown, true
	}
	var oldFiles, newFiles []engine.File
	var oldErr, newErr error
	if hadOld {
		oldFiles, oldErr = c.old.RenderAll([]string{old.Instance})
	}
	if hasNew {
		newFiles, newErr = c.new.RenderAll([]string{newTarget.Instance})
	}
	if oldErr != nil || newErr != nil {
		change.Unknown = fmt.Sprintf("before: %s; after: %s", renderState(oldErr, hadOld), renderState(newErr, hasNew))
		return change, unknown, true
	}
	if !hadOld || !hasNew {
		files, action := newFiles, "add"
		if !hasNew {
			files, action = oldFiles, "remove"
		}
		for _, file := range files {
			if action == "add" {
				change.Files = append(change.Files, migrationFileChange{Action: action, New: file.Path})
			} else {
				change.Files = append(change.Files, migrationFileChange{Action: action, Old: file.Path})
			}
		}
		return change, migrationTargetWork{Target: item, Present: hasNew, Files: files}, true
	}
	change.Files = compareExportFileChanges(oldFiles, newFiles)
	return change, migrationTargetWork{Target: item, Present: true, Files: newFiles}, len(change.Files) != 0
}

func missingMigrationSecret(before, after engine.Loaded, secrets string) string {
	paths := append(engine.ImpliedSecrets(before.Inv, before.Manifests, before.Derived), engine.ImpliedSecrets(after.Inv, after.Manifests, after.Derived)...)
	if len(paths) == 0 {
		return ""
	}
	if secrets == "" {
		return "no secrets root given"
	}
	return ""
}

func migrationTargetKey(t target.Target, oldID, newID string) string {
	owner := t.Node
	if owner == "" {
		owner = t.User
	}
	if owner == oldID {
		owner = newID
	}
	instance := t.Instance
	if rest, ok := strings.CutPrefix(instance, oldID+inventory.QualifiedSep); oldID != newID && ok {
		instance = newID + inventory.QualifiedSep + rest
	} else if rest, ok := strings.CutPrefix(instance, oldID+"-"); oldID != newID && ok {
		instance = newID + "-" + rest
	}
	return owner + "/" + t.Service + "/" + t.Export + "/" + instance
}

func renderState(err error, exists bool) string {
	if !exists {
		return "absent"
	}
	if err != nil {
		return err.Error()
	}
	return "rendered"
}

// compareExportFiles describes each changed file in one line.
func compareExportFiles(oldFiles, newFiles []engine.File) []string {
	var lines []string
	for _, change := range compareExportFileChanges(oldFiles, newFiles) {
		switch change.Action {
		case "add":
			lines = append(lines, "add "+change.New)
		case "remove":
			lines = append(lines, "remove "+change.Old)
		case "update":
			lines = append(lines, "update "+change.New+" (content or mode changed)")
		default:
			state := "content or mode also changed"
			if change.Same {
				state = "content unchanged"
			}
			lines = append(lines, "export path "+change.Old+" -> "+change.New+" ("+state+")")
		}
	}
	return lines
}

// compareExportFileChanges pairs files by their name inside the target, so a
// moved bundle path is one change rather than a removal and an addition.
func compareExportFileChanges(oldFiles, newFiles []engine.File) []migrationFileChange {
	oldByName := map[string]engine.File{}
	newByName := map[string]engine.File{}
	names := map[string]bool{}
	for _, file := range oldFiles {
		oldByName[exportOutputName(file.Path)] = file
		names[exportOutputName(file.Path)] = true
	}
	for _, file := range newFiles {
		newByName[exportOutputName(file.Path)] = file
		names[exportOutputName(file.Path)] = true
	}
	var changes []migrationFileChange
	for _, key := range slices.Sorted(maps.Keys(names)) {
		old, hadOld := oldByName[key]
		newFile, hasNew := newByName[key]
		switch {
		case !hadOld:
			changes = append(changes, migrationFileChange{Action: "add", New: newFile.Path})
		case !hasNew:
			changes = append(changes, migrationFileChange{Action: "remove", Old: old.Path})
		default:
			same := bytes.Equal(old.Bytes, newFile.Bytes) && old.Mode() == newFile.Mode()
			if old.Path != newFile.Path {
				changes = append(changes, migrationFileChange{Action: "move", Old: old.Path, New: newFile.Path, Same: same})
			} else if !same {
				changes = append(changes, migrationFileChange{Action: "update", Old: old.Path, New: newFile.Path})
			}
		}
	}
	return changes
}

func exportOutputName(path string) string {
	parts := strings.Split(filepath.ToSlash(path), "/")
	if len(parts) <= 3 {
		return path
	}
	return strings.Join(parts[3:], "/")
}

func compareMigrationSecrets(rep *migrationReport, before, after engine.Loaded) {
	oldPaths := engine.ImpliedSecrets(before.Inv, before.Manifests, before.Derived)
	newPaths := engine.ImpliedSecrets(after.Inv, after.Manifests, after.Derived)
	oldSet, newSet := map[string]bool{}, map[string]bool{}
	for _, path := range oldPaths {
		oldSet[path.String()] = true
	}
	for _, path := range newPaths {
		newSet[path.String()] = true
	}
	var changes []string
	for path := range oldSet {
		if !newSet[path] {
			changes = append(changes, "removed: "+mdCode(path))
		}
	}
	for path := range newSet {
		if !oldSet[path] {
			changes = append(changes, "added: "+mdCode(path))
		}
	}
	slices.Sort(changes)
	rep.Secrets = changes
}
