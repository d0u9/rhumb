package migrate

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
	"github.com/d0u9/rhumb/validate"
)

// Snapshot lets a caller inspect the same validated before/after
// inventory used by the report. Returning true stops before report rendering.
func Snapshot(out io.Writer, o Options, snapshot func(before, after engine.Loaded) bool) error {
	var inspect func(before, after engine.Loaded, _ []resolve.Change) bool
	if snapshot != nil {
		inspect = func(before, after engine.Loaded, _ []resolve.Change) bool { return snapshot(before, after) }
	}
	return plan(out, o, false, inspect)
}

// plan builds the preview; applying words the report for an Apply. snapshot
// also receives every reference the preview rewrote, for the file writer.
func plan(out io.Writer, o Options, applying bool, snapshot func(before, after engine.Loaded, changes []resolve.Change) bool) error {
	root := o.Root
	if root == "" {
		return errors.New("no generator root given")
	}
	oldID, newID := o.Node.From, o.Node.To
	networkChanges, instanceChanges, routeChanges, publishedChanges, hostChanges := o.Networks, o.Instances, o.Routes, o.Published, o.Hosts

	if oldID == newID && len(networkChanges) == 0 && len(instanceChanges) == 0 && len(routeChanges) == 0 && len(publishedChanges) == 0 && len(hostChanges) == 0 {
		return errors.New("give a new node ID, network name, or address")
	}

	l, err := engine.Load(root)
	if err != nil {
		return err
	}
	if broken := inventory.BrokenFiles(l.Inv); len(broken) != 0 {
		return fmt.Errorf("current inventory is broken:\n  %s", strings.Join(broken, "\n  "))
	}
	if issues := validate.Validate(l.Resolved, l.Manifests, l.Exports, l.Derived, nil); len(issues) != 0 {
		return fmt.Errorf("current inventory has %d validation problems; run rhumb check first: %s", len(issues), issues[0].Message)
	}

	// The preview edits one deep copy; the loaded snapshot stays the source
	// for the before/after diff.
	inv := l.Inv.Clone()
	index := -1
	for i := range inv.Nodes {
		if inv.Nodes[i].ID == oldID {
			index = i
		}
		if newID != oldID && inv.Nodes[i].ID == newID {
			return fmt.Errorf("node %q already exists", newID)
		}
	}
	if index < 0 {
		return fmt.Errorf("node %q not found", oldID)
	}
	before := l.Inv.Nodes[index]
	// Validate the whole set against the original names before any rename.
	// This rejects ambiguous chains and swaps such as A -> B, B -> C.
	for _, change := range networkChanges {
		if !migrationNodeNetworks(inv, before)[change.From] {
			return fmt.Errorf("node %q has no address on network %q", oldID, change.From)
		}
		if change.From != change.To {
			for _, name := range l.Inv.Networks {
				if name == change.To {
					return fmt.Errorf("network %q already exists", change.To)
				}
			}
		}
	}
	if err := applyHostChanges(inv, index, hostChanges); err != nil {
		return err
	}
	renamedRefs := map[string][]string{}
	var changes []resolve.Change
	for _, change := range networkChanges {
		if change.From != change.To {
			var renamed []resolve.Change
			renamedRefs[change.From], renamed, err = renameInventoryNetwork(inv, change.From, change.To)
			if err != nil {
				return err
			}
			changes = append(changes, renamed...)
		}
	}
	scoped := scopedRouteRenames(inv, oldID, newID)
	changes = append(changes, renameMigrationNode(inv, index, newID)...)
	// A node's file is named after it, so a renamed node moves to a new file.
	if oldPath := inv.Nodes[index].Path; oldID != newID && oldPath != "" {
		newPath := filepath.Join(filepath.Dir(oldPath), newID+".yaml")
		node := &inv.Nodes[index]
		node.Path = newPath
		for i := range node.Instances {
			if node.Instances[i].Path == oldPath {
				node.Instances[i].Path = newPath
			}
		}
		for i := range node.Overrides {
			if node.Overrides[i].Path == oldPath {
				node.Overrides[i].Path = newPath
			}
		}
		for i := range node.Processes {
			if node.Processes[i].Path == oldPath {
				node.Processes[i].Path = newPath
			}
		}
	}
	publishedRefs, err := renameMigrationPublished(inv, l.Resolved, index, oldID, publishedChanges)
	if err != nil {
		return err
	}
	instanceRefs, renamed, err := renameMigrationInstances(inv, l.Resolved, index, oldID, instanceChanges)
	if err != nil {
		return err
	}
	changes = append(changes, renamed...)
	_, renamed, err = renameMigrationRoutes(inv, scoped)
	if err != nil {
		return err
	}
	changes = append(changes, renamed...)
	routeRefs, renamed, err := renameMigrationRoutes(inv, routeChanges)
	if err != nil {
		return err
	}
	changes = append(changes, renamed...)

	inv.ResolveHosts()
	graph := resolve.Resolve(inv)
	after, err := derive.Derive(graph, l.Manifests)
	if err != nil {
		return fmt.Errorf("target inventory cannot derive routes: %w", err)
	}
	if issues := validate.Validate(graph, l.Manifests, l.Exports, after, nil); len(issues) != 0 {
		return fmt.Errorf("target inventory has %d validation problems: %s", len(issues), issues[0].Message)
	}
	newLoaded := l
	newLoaded.Inv, newLoaded.Derived = inv, after
	newLoaded.Resolved = graph
	if snapshot != nil && snapshot(l, newLoaded, changes) {
		return nil
	}

	if _, err := parseMigrationScenario(o.Scenario); err != nil {
		return err
	}
	rep := &migrationReport{OldID: oldID, NewID: newID, Root: root, Inventory: before.Path, Apply: applying}
	if oldID != newID {
		rep.Edits = append(rep.Edits, migrationChangeRow{Kind: "Node ID", Before: oldID, After: newID})
	}
	for _, c := range hostChanges {
		rep.Edits = append(rep.Edits, migrationChangeRow{Kind: "Host " + c.Kind + " " + hostChangeTarget(c), Before: c.From, After: c.To, Refs: []string{inventory.HostSource(before.Host)}})
	}
	for _, change := range networkChanges {
		if change.From != change.To {
			rep.Edits = append(rep.Edits, migrationChangeRow{Kind: "Network name", Before: change.From, After: change.To, Refs: renamedRefs[change.From]})
		}

	}
	renames := map[string]string{}
	for _, change := range instanceChanges {
		renames[change.From] = change.To
		rep.Edits = append(rep.Edits, migrationChangeRow{Kind: "Instance ID", Before: change.From, After: change.To, Refs: instanceRefs[change.From]})
	}
	for _, change := range routeChanges {
		rep.Edits = append(rep.Edits, migrationChangeRow{Kind: "Route name", Before: change.From, After: change.To, Refs: routeRefs[change.From]})
		rep.NodeMatches = append(rep.NodeMatches, migrationTextMatch{Path: "routes.yaml", Kind: "route key", Term: change.From,
			Text: "opaque instance values, deploy settings and service templates may use this route name as a key"})
	}
	for _, change := range publishedChanges {
		rep.Edits = append(rep.Edits, migrationChangeRow{Kind: "Published name " + change.Instance + ":" + change.Port, Before: publishedRefs[change.key()], After: change.To})
	}

	// The edge key denotes the same route connection across a node rename.
	// A derived client ID starts with its node ID, so normalize that prefix.
	oldEdges := map[string]derive.Edge{}
	for _, edge := range l.Derived.Edges {
		oldEdges[edgeKey(edge, oldID, newID)] = edge
	}
	newEdges := map[string]derive.Edge{}
	for _, edge := range after.Edges {
		newEdges[edgeKey(edge, newID, newID)] = edge
	}
	keys := map[string]bool{}
	for key := range oldEdges {
		keys[key] = true
	}
	for key := range newEdges {
		keys[key] = true
	}
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		old, was := oldEdges[key]
		new, is := newEdges[key]
		if !was || !is || old.Address != new.Address || old.Network != new.Network || old.Port != new.Port {
			rep.Edges = append(rep.Edges, migrationEdgeChange{Key: key, Before: edgeAddress(old, was), After: edgeAddress(new, is)})
		}
	}
	rep.Work = compareMigrationTargets(rep, l, newLoaded, root, o.Secrets, oldID, newID)
	compareMigrationSecrets(rep, l, newLoaded)
	migrationDNSReview(rep, l, newLoaded, oldID, newID, oldID != newID || len(networkChanges) != 0 || len(hostChanges) != 0, instanceChanges)
	if err := reportServiceReferences(rep, root, oldID, before, networkChanges, instanceChanges, routeChanges, hostChanges); err != nil {
		return err
	}
	rep.Procedure = buildMigrationProcedure(l, newLoaded, oldID, newID, root, o.Secrets, o.Scenario, renames)
	_, err = out.Write(rep.markdown())
	return err
}

// Report renders a migration report without applying it.
func Report(o Options) ([]byte, error) {
	var report bytes.Buffer
	if err := Snapshot(&report, o, nil); err != nil {
		return nil, err
	}
	return report.Bytes(), nil
}

func edgeKey(edge derive.Edge, sourceID, targetID string) string {
	from := edge.FromInstance
	if from == "" {
		from = edge.From.Instance + ":" + edge.From.Port
	} else if rest, ok := strings.CutPrefix(from, sourceID+"-"); sourceID != targetID && ok {
		from = targetID + "-" + rest
	}
	return edge.Route + " " + from + " -> " + edge.To.Instance + ":" + edge.To.Port
}

func edgeAddress(edge derive.Edge, exists bool) string {
	if !exists {
		return "(absent)"
	}
	if edge.Link != "" {
		// Adding a link changes an edge without changing its route, so
		// which link and who now dials is part of what changed.
		return fmt.Sprintf("%s:%d [%s] via %s, dialled by %s", edge.Address, edge.Port, edge.Network, edge.Link, edge.Dialer)
	}
	return fmt.Sprintf("%s:%d [%s]", edge.Address, edge.Port, edge.Network)
}

// renameInventoryNetwork renames a network in networks.yaml and every
// reference to it in the snapshot. It does not infer meaning from opaque
// values or text.
func renameInventoryNetwork(inv *inventory.Root, oldName, newName string) ([]string, []resolve.Change, error) {
	if slices.Contains(inv.Networks, newName) {
		return nil, nil, fmt.Errorf("network %q already exists", newName)
	}
	i := slices.Index(inv.Networks, oldName)
	if i < 0 {
		return nil, nil, fmt.Errorf("network %q is not in networks.yaml", oldName)
	}
	renamed := resolve.Rename(inv, resolve.TargetNetwork, map[string]string{oldName: newName})
	refs := []string{"networks.yaml: networks"}
	for _, c := range renamed {
		refs = append(refs, c.Where)
	}
	inv.Networks[i] = newName
	if info, ok := inv.NetworkInfo[oldName]; ok {
		delete(inv.NetworkInfo, oldName)
		info.Name = newName
		inv.NetworkInfo[newName] = info
	}
	inv.ResolveHosts()
	slices.Sort(refs)
	return refs, renamed, nil
}
