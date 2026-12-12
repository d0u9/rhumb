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
	var inspect func(before, after engine.Loaded, _ plannedEdit) bool
	if snapshot != nil {
		inspect = func(before, after engine.Loaded, _ plannedEdit) bool { return snapshot(before, after) }
	}
	normalized, err := normalizeOptions(o)
	if err != nil {
		return err
	}
	return plan(out, normalized, false, inspect)
}

// plan builds the preview; applying words the report for an Apply. snapshot
// also receives every reference the preview rewrote, for the file writer.
func plan(out io.Writer, o Options, applying bool, snapshot func(before, after engine.Loaded, edit plannedEdit) bool) error {
	if err := checkPlanRequest(o); err != nil {
		return err
	}
	root := o.Root
	oldID, newID := o.Node.From, o.Node.To
	l, err := engine.Load(root)
	if err != nil {
		return err
	}
	if issues := validate.Check(engine.CheckInput(l)); len(issues) != 0 {
		return fmt.Errorf("current inventory has %d validation problems; run rhumb check first: %s", len(issues), issues[0].Message)
	}
	edit, err := editMigrationInventory(l, o)
	if err != nil {
		return err
	}
	newLoaded, err := deriveMigrationTarget(l, edit.inv)
	if err != nil {
		return err
	}
	if snapshot != nil && snapshot(l, newLoaded, edit) {
		return nil
	}

	if !applying {
		edits, err := buildMigrationEdits(root, l, newLoaded, edit.changes, edit.routes)
		if err != nil {
			return err
		}
		if err := validateStagedMigration(root, edits, newLoaded); err != nil {
			return err
		}
	}
	if _, err := parseMigrationScenario(o.Scenario); err != nil {
		return err
	}
	before := l.Inv.Nodes[edit.index]
	rep := newMigrationReport(o, applying, before, edit)
	rep.Edges = migrationEdgeChanges(l.Derived, newLoaded.Derived, oldID, newID)
	rep.Work = compareMigrationTargets(rep, l, newLoaded, o)
	compareMigrationSecrets(rep, l, newLoaded)
	migrationDNSReview(rep, l, newLoaded, oldID, newID, oldID != newID || len(o.Networks) != 0 || len(o.Hosts) != 0, o.Instances)
	if err := reportServiceReferences(rep, root, oldID, before, l.Resolved.Processes(oldID), o.Networks, o.Instances, o.Routes, o.Hosts, edit.changes, migrationNodeFileMoves(l.Inv, newLoaded.Inv)); err != nil {
		return err
	}
	renames := map[string]string{}
	for _, change := range o.Instances {
		renames[change.From] = change.To
	}
	rep.Procedure = buildMigrationProcedure(l, newLoaded, oldID, newID, root, o.Secrets, o.Scenario, renames)
	_, err = out.Write(rep.markdown())
	return err
}

// checkPlanRequest refuses a request with no root or nothing to change.
func checkPlanRequest(o Options) error {
	if o.Root == "" {
		return errors.New("no generator root given")
	}
	if o.changesNothing() {
		return errors.New("give a new node ID, network name, or address")
	}
	return nil
}

// changesNothing reports a request that renames and edits nothing.
func (o Options) changesNothing() bool {
	return o.Node.From == o.Node.To && len(o.Networks)+len(o.Instances)+len(o.Routes)+len(o.Published)+len(o.Hosts) == 0
}

// plannedEdit is the edited copy of the inventory and the references each
// requested change rewrote.
type plannedEdit struct {
	inv           *inventory.Root
	index         int
	changes       []resolve.Change
	networkRefs   map[string][]string
	publishedRefs map[string]string
	instanceRefs  map[string][]string
	routeRefs     map[string][]string
	// routes is every route's final name, scoped routes of a renamed node
	// included: the one place it is decided.
	routes []Rename
}

// editMigrationInventory applies every requested change to one deep copy;
// the loaded snapshot stays the source for the before/after diff.
func editMigrationInventory(l engine.Loaded, o Options) (plannedEdit, error) {
	oldID, newID := o.Node.From, o.Node.To
	edit := plannedEdit{inv: l.Inv.Clone(), networkRefs: map[string][]string{}}
	inv := edit.inv
	index, err := findMigrationNode(inv, oldID, newID)
	if err != nil {
		return edit, err
	}
	edit.index = index
	if err := checkNetworkChanges(l.Inv, inv, l.Inv.Nodes[index], oldID, o.Networks); err != nil {
		return edit, err
	}
	if err := applyHostChanges(inv, index, o.Hosts); err != nil {
		return edit, err
	}
	edit.routes = combinedRouteRenames(inv, o)
	for _, change := range o.Networks {
		if change.From == change.To {
			continue
		}
		var scopeRoutes []string
		if slices.Contains(inv.Nodes[index].ContainerNames(), change.From) {
			refs, routes, err := resolve.RenameContainerNetwork(inv, l.Resolved, index, change.From, change.To)
			if err != nil {
				return edit, err
			}
			for _, ref := range refs {
				edit.networkRefs[change.From] = append(edit.networkRefs[change.From], ref.Where)
			}
			edit.changes = append(edit.changes, refs...)
			scopeRoutes = routes
		} else {
			scopeRoutes = resolve.RoutesInScope(inv, change.From)
			var renamed []resolve.Change
			edit.networkRefs[change.From], renamed, err = renameInventoryNetwork(inv, change.From, change.To)
			if err != nil {
				return edit, err
			}
			edit.changes = append(edit.changes, renamed...)
		}
		for _, route := range scopeRoutes {
			_, local := inventory.RouteScope(route)
			if i := slices.IndexFunc(edit.routes, func(c Rename) bool { return c.From == route }); i >= 0 {
				edit.routes[i].To = routeDestination(route, edit.routes[i].To, map[string]string{change.From: change.To})
			} else {
				edit.routes = append(edit.routes, Rename{From: route, To: inventory.QualifiedID(change.To, local)})
			}
		}
	}
	edit.changes = append(edit.changes, renameMigrationNode(inv, index, newID)...)
	if err := moveMigrationNodeFile(inv, index, oldID, newID); err != nil {
		return edit, err
	}
	if edit.publishedRefs, err = renameMigrationPublished(inv, l.Resolved, index, oldID, o.Published); err != nil {
		return edit, err
	}
	edit.changes = append(edit.changes, renameRouteEntryNames(inv, l.Resolved, oldID, o.Published, edit.publishedRefs)...)
	var renamed []resolve.Change
	if edit.instanceRefs, renamed, err = renameMigrationInstances(inv, l.Resolved, index, oldID, o.Instances); err != nil {
		return edit, err
	}
	edit.changes = append(edit.changes, renamed...)
	if edit.routeRefs, renamed, err = renameMigrationRoutes(inv, edit.routes); err != nil {
		return edit, err
	}
	edit.changes = append(edit.changes, renamed...)
	return edit, nil
}

// findMigrationNode is the index of the node being moved, refusing a
// destination ID another node already has.
func findMigrationNode(inv *inventory.Root, oldID, newID string) (int, error) {
	index := -1
	for i := range inv.Nodes {
		if inv.Nodes[i].ID == oldID {
			index = i
		}
		if newID != oldID && inv.Nodes[i].ID == newID {
			return -1, fmt.Errorf("node %q already exists", newID)
		}
	}
	if index < 0 {
		return -1, fmt.Errorf("node %q not found", oldID)
	}
	return index, nil
}

// checkNetworkChanges validates the whole set against the original names
// before any rename, rejecting ambiguous chains and swaps such as A -> B,
// B -> C.
func checkNetworkChanges(original, inv *inventory.Root, before inventory.Node, oldID string, changes []Rename) error {
	for _, change := range changes {
		if !migrationNodeNetworks(inv, before)[change.From] && !slices.Contains(before.ContainerNames(), change.From) {
			return fmt.Errorf("node %q has no address on network %q", oldID, change.From)
		}
		if change.From != change.To && slices.Contains(original.Networks, change.To) {
			return fmt.Errorf("network %q already exists", change.To)
		}
	}
	return nil
}

// moveMigrationNodeFile points a renamed node, and everything authored in
// its file, at the new file: a node's file is named after it.
func moveMigrationNodeFile(inv *inventory.Root, index int, oldID, newID string) error {
	node := &inv.Nodes[index]
	if oldID == newID || node.Path == "" {
		return nil
	}
	oldPath := node.Path
	pattern, err := inventory.CompileNamePattern(inv.Naming.Match.Nodes)
	if err != nil {
		return err
	}
	group, _, grouped := inventory.MatchNodeGroup(pattern, newID)
	if grouped {
		if group != "" && (!filepath.IsLocal(group) || filepath.Base(group) != group || group == ".") {
			return fmt.Errorf("node %q names an invalid group directory %q", newID, group)
		}
		node.Group = group
	}
	node.Path = filepath.Join(inventory.NodesDir, node.Group, newID+".yaml")
	for i := range node.Instances {
		node.Instances[i].Path = inventory.MovedProgramPath(node.Instances[i].Path, oldPath, node.Path)
	}
	for i := range node.Overrides {
		node.Overrides[i].Path = inventory.MovedProgramPath(node.Overrides[i].Path, oldPath, node.Path)
	}
	return nil
}

// deriveMigrationTarget resolves and derives the edited inventory and
// checks it. The original load passed Check and the service files have
// not changed, so only the edited inventory can add problems.
func deriveMigrationTarget(l engine.Loaded, inv *inventory.Root) (engine.Loaded, error) {
	inv = inv.Normalized()
	graph := resolve.Resolve(inv)
	after, err := derive.Derive(graph, l.Manifests)
	if err != nil {
		return engine.Loaded{}, fmt.Errorf("target inventory cannot derive routes: %w", err)
	}
	newLoaded := l
	newLoaded.Inv, newLoaded.Derived, newLoaded.Resolved = inv, after, graph
	newLoaded.Problems = slices.Clone(inv.Problems)
	newLoaded.ResolveProvidedValues()
	if issues := validate.Check(engine.CheckInput(newLoaded)); len(issues) != 0 {
		return engine.Loaded{}, fmt.Errorf("target inventory has %d validation problems: %s", len(issues), issues[0].Message)
	}
	return newLoaded, nil
}

// newMigrationReport starts the report with one row per requested edit.
func newMigrationReport(o Options, applying bool, before inventory.Node, edit plannedEdit) *migrationReport {
	oldID, newID := o.Node.From, o.Node.To
	rep := &migrationReport{OldID: oldID, NewID: newID, Root: o.Root, Inventory: before.Path, Apply: applying}
	if oldID != newID {
		rep.Edits = append(rep.Edits, migrationChangeRow{Kind: "Node ID", Before: oldID, After: newID})
	}
	for _, c := range o.Hosts {
		rep.Edits = append(rep.Edits, migrationChangeRow{Kind: "Host " + c.Kind + " " + hostChangeTarget(c), Before: c.From, After: c.To, Refs: []string{inventory.HostSource(before.Host)}})
	}
	for _, change := range o.Networks {
		if change.From != change.To {
			rep.Edits = append(rep.Edits, migrationChangeRow{Kind: "Network name", Before: change.From, After: change.To, Refs: edit.networkRefs[change.From]})
		}

	}
	for _, change := range o.Instances {
		rep.Edits = append(rep.Edits, migrationChangeRow{Kind: "Instance ID", Before: change.From, After: change.To, Refs: edit.instanceRefs[change.From]})
	}
	finalRoute := map[string]string{}
	for _, change := range edit.routes {
		finalRoute[change.From] = change.To
	}
	for _, change := range o.Routes {
		rep.Edits = append(rep.Edits, migrationChangeRow{Kind: "Route name", Before: change.From, After: finalRoute[change.From], Refs: edit.routeRefs[change.From]})
		rep.NodeMatches = append(rep.NodeMatches, migrationTextMatch{Path: inventory.RoutesFilename, Kind: "route key", Term: change.From,
			Text: "opaque instance values, deploy settings and service templates may use this route name as a key"})
	}
	for _, change := range o.Published {
		rep.Edits = append(rep.Edits, migrationChangeRow{Kind: "Published name " + change.Instance + ":" + change.Port, Before: edit.publishedRefs[change.key()], After: change.To})
	}
	return rep
}

// migrationEdgeChanges lists every route connection whose address changed.
// The edge key denotes the same connection across a node rename; a derived
// client ID starts with its node ID, so that prefix is normalized.
func migrationEdgeChanges(before, after *derive.Model, oldID, newID string) []migrationEdgeChange {
	var out []migrationEdgeChange
	oldEdges := map[string]derive.Edge{}
	for edge := range before.Edges() {
		oldEdges[edgeKey(edge, oldID, newID)] = edge
	}
	newEdges := map[string]derive.Edge{}
	for edge := range after.Edges() {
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
			out = append(out, migrationEdgeChange{Key: key, Before: edgeAddress(old, was), After: edgeAddress(new, is)})
		}
	}
	return out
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
	refs := []string{inventory.NetworksFilename + ": " + inventory.YAMLKey("networksFile.Networks")}
	for _, c := range renamed {
		refs = append(refs, c.Where)
	}
	inv.Networks[i] = newName
	if info, ok := inv.NetworkInfo[oldName]; ok {
		delete(inv.NetworkInfo, oldName)
		info.Name = newName
		inv.NetworkInfo[newName] = info
	}
	slices.Sort(refs)
	return refs, renamed, nil
}
