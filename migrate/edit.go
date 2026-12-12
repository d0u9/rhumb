package migrate

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"

	yaml "gopkg.in/yaml.v3"

	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

type migrationEdit struct {
	path     string // relative to the generator root
	original []byte
	replaced []byte
	mode     os.FileMode
	// moveTo, when set, is where the replaced file is written instead of
	// path, which is then removed: a renamed node's file.
	moveTo string
}

type migrationYAML struct {
	root  string
	files map[string]*migrationYAMLFile
}

type migrationYAMLFile struct {
	doc      yaml.Node
	original []byte
	mode     os.FileMode
	changed  bool
	// anchored is every anchored value a reference rewrite changed. An
	// alias of one left in the file is no reference, so it would change
	// meaning with it.
	anchored []*yaml.Node
}

func (m *migrationYAML) file(path string) (*migrationYAMLFile, error) {
	if file := m.files[path]; file != nil {
		return file, nil
	}
	if path == "" || filepath.IsAbs(path) || filepath.Clean(path) != path || path == ".." || len(path) >= 3 && path[:3] == "../" {
		return nil, fmt.Errorf("unsafe inventory path %q", path)
	}
	abs := filepath.Join(m.root, path)
	parent := filepath.Dir(path)
	for parent != "." {
		info, err := os.Lstat(filepath.Join(m.root, parent))
		if err != nil {
			return nil, err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%s has a non-directory or symlink ancestor", path)
		}
		parent = filepath.Dir(parent)
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return nil, err
	}
	file := &migrationYAMLFile{original: data, mode: info.Mode().Perm()}
	if err := yaml.Unmarshal(data, &file.doc); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	m.files[path] = file
	return file, nil
}

func migrationMap(node *yaml.Node, key string) (*yaml.Node, *yaml.Node) {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil, nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i], node.Content[i+1]
		}
	}
	return nil, nil
}

func migrationRoot(doc *yaml.Node) *yaml.Node {
	if doc != nil && len(doc.Content) == 1 {
		return doc.Content[0]
	}
	return nil
}

func migrationScalar(node *yaml.Node, old, next, where string) (bool, error) {
	if node == nil || node.Kind != yaml.ScalarNode || node.Value != old {
		return false, fmt.Errorf("stale migration field %s: expected %q", where, old)
	}
	if old == next {
		return false, nil
	}
	node.Value = next
	return true, nil
}

func migrationSetField(mapping *yaml.Node, key, old, next, where string) (bool, error) {
	if old == next {
		return false, nil
	}
	_, value := migrationMap(mapping, key)
	return migrationScalar(value, old, next, where)
}

func migrationSetSequence(node *yaml.Node, old, next []string, where string) (bool, error) {
	if len(old) != len(next) {
		return false, fmt.Errorf("migration cannot change sequence length at %s", where)
	}
	changed := false
	for i := range old {
		if old[i] == next[i] {
			continue
		}
		if node == nil || node.Kind != yaml.SequenceNode || i >= len(node.Content) {
			return false, fmt.Errorf("missing migration sequence at %s", where)
		}
		one, err := migrationScalar(node.Content[i], old[i], next[i], where)
		if err != nil {
			return false, err
		}
		changed = changed || one
	}
	return changed, nil
}

func migrationInstanceNode(doc *yaml.Node, id string) *yaml.Node {
	root := migrationRoot(doc)
	if root == nil {
		return nil
	}
	if root.Kind == yaml.MappingNode {
		if _, idNode := migrationMap(root, inventory.YAMLKey("Program.Name")); idNode != nil && idNode.Value == id {
			return root
		}
		_, root = migrationMap(root, inventory.YAMLKey("nodeFile.Instances"))
	}
	if root != nil && root.Kind == yaml.SequenceNode {
		for _, candidate := range root.Content {
			if _, idNode := migrationMap(candidate, inventory.YAMLKey("Program.Name")); idNode != nil && idNode.Value == id {
				return candidate
			}
		}
	}
	return nil
}

func (m *migrationYAML) patchInstance(source, target inventory.Program) error {
	if inventory.LocalName(source.ID) == inventory.LocalName(target.ID) && migrationPublishedEqual(source.Ports, target.Ports) {
		return nil
	}
	file, err := m.file(source.Path)
	if err != nil {
		return err
	}
	instance := migrationInstanceNode(&file.doc, inventory.LocalName(source.ID))
	if instance == nil {
		return fmt.Errorf("%s: instance %q was not found", source.Path, inventory.LocalName(source.ID))
	}
	changed, err := migrationSetField(instance, inventory.YAMLKey("Program.Name"), inventory.LocalName(source.ID), inventory.LocalName(target.ID), source.Path+": "+inventory.YAMLKey("Program.Name"))
	if err != nil {
		return err
	}
	file.changed = file.changed || changed
	_, ports := migrationMap(instance, inventory.YAMLKey("Program.Ports"))
	for portName, sourcePort := range source.Ports {
		targetPort := target.Ports[portName]
		if slices.Equal(sourcePort.Names, targetPort.Names) {
			continue
		}
		_, port := migrationMap(ports, portName)
		_, published := migrationMap(port, inventory.YAMLKey("portYAML.Published"))
		for i, before := range sourcePort.Names {
			if before == targetPort.Names[i] {
				continue
			}
			value := published
			where := source.Path + ": ports." + portName + ".published"
			if published != nil && published.Kind == yaml.SequenceNode && i < len(published.Content) {
				value, where = published.Content[i], fmt.Sprintf("%s[%d]", where, i)
			}
			changed, err := migrationScalar(value, before, targetPort.Names[i], where)
			if err != nil {
				return err
			}
			file.changed = file.changed || changed
		}
	}
	return nil
}

func migrationPublishedEqual(old, next inventory.Ports) bool {
	for name, port := range old {
		if !slices.Equal(port.Names, next[name].Names) {
			return false
		}
	}
	return true
}

func (m *migrationYAML) patchNodes(old, next *inventory.Root) error {
	if len(old.Nodes) != len(next.Nodes) {
		return errors.New("migration changed node count")
	}
	for i, source := range old.Nodes {
		target := next.Nodes[i]
		file, err := m.file(source.Path)
		if err != nil {
			return err
		}
		mapping := migrationRoot(&file.doc)
		if err := m.checkExternalNodeDirectoryMove(old, source, target, mapping); err != nil {
			return err
		}
		changed, err := migrationSetField(mapping, inventory.YAMLKey("Node.ID"), source.ID, target.ID, source.Path+": "+inventory.YAMLKey("Node.ID"))
		if err != nil {
			return err
		}
		file.changed = file.changed || changed
		if len(source.Instances) != len(target.Instances) ||
			len(source.Overrides) != len(target.Overrides) {
			return errors.New("migration changed instance count")
		}
		for j, inst := range source.Instances {
			if err := m.patchInstance(inst.Program, target.Instances[j].Program); err != nil {
				return err
			}
		}
		for j, o := range source.Overrides {
			if err := m.patchInstance(o.Pinned(), target.Overrides[j].Pinned()); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *migrationYAML) checkExternalNodeDirectoryMove(old *inventory.Root, source, target inventory.Node, mapping *yaml.Node) error {
	if filepath.Dir(source.Path) == filepath.Dir(target.Path) {
		return nil
	}
	_, instances := migrationMap(mapping, inventory.YAMLKey("nodeFile.Instances"))
	_, directory := migrationMap(instances, inventory.YAMLKey("instancesRef.Directory"))
	if directory == nil {
		return nil
	}
	from := filepath.Join(filepath.Dir(source.Path), directory.Value)
	if len(source.Instances)+len(source.Overrides) == 0 {
		return fmt.Errorf("cannot move empty instance directory %s with node %s; move it and its node file together", from, source.ID)
	}
	for _, other := range old.Nodes {
		if other.ID != source.ID && nodeUsesInstanceDirectory(other, from) {
			return fmt.Errorf("cannot move instance directory %s; nodes %s and %s share it", from, source.ID, other.ID)
		}
	}
	to := filepath.Join(filepath.Dir(target.Path), directory.Value)
	if _, err := os.Lstat(filepath.Join(m.root, to)); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return err
		}
		return fmt.Errorf("cannot move instance directory %s; %s already exists", from, to)
	}
	return nil
}

func nodeUsesInstanceDirectory(node inventory.Node, dir string) bool {
	return slices.ContainsFunc(node.Instances, func(inst inventory.Instance) bool {
		return filepath.Dir(inst.Path) == dir
	}) || slices.ContainsFunc(node.Overrides, func(override inventory.Override) bool {
		return filepath.Dir(override.Path) == dir
	})
}

func (m *migrationYAML) patchNetworks(old, next *inventory.Root) error {
	if len(old.Networks) != len(next.Networks) {
		return errors.New("migration changed network count")
	}
	if reflect.DeepEqual(old.Networks, next.Networks) {
		return nil
	}
	file, err := m.file(inventory.NetworksFilename)
	if err != nil {
		return err
	}
	mapping := migrationRoot(&file.doc)
	_, sequence := migrationMap(mapping, inventory.YAMLKey("networksFile.Networks"))
	for i := range old.Networks {
		if old.Networks[i] == next.Networks[i] {
			continue
		}
		if sequence == nil || sequence.Kind != yaml.SequenceNode || i >= len(sequence.Content) {
			return errors.New("missing migration sequence at networks.yaml: networks")
		}
		// Each entry is {name, subnet, gateway}; only the name changes.
		_, name := migrationMap(sequence.Content[i], inventory.YAMLKey("Network.Name"))
		changed, err := migrationScalar(name, old.Networks[i], next.Networks[i], inventory.NetworksFilename+": "+inventory.YAMLKey("networksFile.Networks")+"["+strconv.Itoa(i)+"]."+inventory.YAMLKey("Network.Name"))
		if err != nil {
			return err
		}
		file.changed = file.changed || changed
	}
	return nil
}

func (m *migrationYAML) patchHosts(old, next *inventory.Root) error {
	if reflect.DeepEqual(old.Hosts, next.Hosts) {
		return nil
	}
	if len(old.Hosts) != len(next.Hosts) {
		return errors.New("migration cannot create or remove hosts")
	}
	file, err := m.file(inventory.HostsFilename)
	if err != nil {
		return err
	}
	root := migrationRoot(&file.doc)
	// Root merges can own hosts too; materialize before locating their source.
	if err := detachHostAliases(root); err != nil {
		return err
	}
	_, hosts := migrationMap(root, inventory.YAMLKey("hostsFile.Hosts"))
	if hosts == nil {
		hosts = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: inventory.YAMLKey("hostsFile.Hosts")}, hosts)
	}
	if hosts.Kind != yaml.MappingNode {
		return errors.New("hosts must be a mapping")
	}
	for _, key := range slices.Sorted(maps.Keys(next.Hosts)) {
		h := next.Hosts[key]
		prior, existed := old.Hosts[key]
		if existed && reflect.DeepEqual(prior, h) {
			continue
		}
		var desired yaml.Node
		if err := desired.Encode(h); err != nil {
			return err
		}
		_, current := migrationMap(hosts, key)
		if !existed || current == nil {
			return fmt.Errorf("host %q has no authored source", key)
		}
		var before yaml.Node
		if err := before.Encode(prior); err != nil {
			return err
		}
		if err := patchHostYAML(current, &before, &desired); err != nil {
			return fmt.Errorf("host %s: %w", key, err)
		}
		file.changed = true
	}
	if len(next.Hosts) < len(old.Hosts) {
		return errors.New("migration cannot remove hosts")
	}
	return nil
}

// Alias expansion preserves each host's current values during scoped edits.
func detachHostAliases(node *yaml.Node) error {
	if node.Kind == yaml.AliasNode {
		expanded, err := cloneMigrationYAML(node, map[*yaml.Node]bool{})
		if err != nil {
			return err
		}
		*node = *expanded
	}
	for _, child := range node.Content {
		if err := detachHostAliases(child); err != nil {
			return err
		}
	}
	if node.Kind == yaml.MappingNode {
		return flattenHostMerges(node)
	}
	return nil
}

// Materialize effective keys so removing a field cannot reveal its merged value.
func flattenHostMerges(node *yaml.Node) error {
	held := map[string]bool{}
	var content []*yaml.Node
	var merges []*yaml.Node
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		if key.Tag == "!!merge" {
			merges = append(merges, value)
			for _, comment := range []string{key.HeadComment, key.LineComment, key.FootComment, value.HeadComment, value.LineComment, value.FootComment} {
				if comment != "" {
					if node.FootComment != "" {
						node.FootComment += "\n"
					}
					node.FootComment += comment
				}
			}
		} else {
			held[key.Value] = true
			content = append(content, key, value)
		}
	}
	if len(merges) == 0 {
		return nil
	}
	for _, merge := range merges {
		sources := []*yaml.Node{merge}
		if merge.Kind == yaml.SequenceNode {
			sources = merge.Content
		}
		for _, source := range sources {
			if source.Kind != yaml.MappingNode {
				return errors.New("host YAML merge requires mappings")
			}
			for i := 0; i+1 < len(source.Content); i += 2 {
				key, value := source.Content[i], source.Content[i+1]
				if !held[key.Value] {
					held[key.Value] = true
					content = append(content, key, value)
				}
			}
		}
	}
	node.Content = content
	return nil
}

func cloneMigrationYAML(node *yaml.Node, active map[*yaml.Node]bool) (*yaml.Node, error) {
	if node == nil || active[node] {
		return nil, errors.New("invalid or cyclic YAML alias")
	}
	active[node] = true
	defer delete(active, node)
	if node.Kind == yaml.AliasNode {
		copy, err := cloneMigrationYAML(node.Alias, active)
		if err != nil {
			return nil, err
		}
		for _, comment := range []string{node.HeadComment, node.LineComment, node.FootComment} {
			if comment == "" {
				continue
			}
			// The YAML emitter drops line comments on expanded block mappings.
			if copy.HeadComment != "" {
				copy.HeadComment += "\n"
			}
			copy.HeadComment += comment
		}
		return copy, nil
	}
	copy := *node
	copy.Anchor, copy.Alias = "", nil
	copy.Content = nil
	for _, child := range node.Content {
		next, err := cloneMigrationYAML(child, active)
		if err != nil {
			return nil, err
		}
		copy.Content = append(copy.Content, next)
	}
	return &copy, nil
}

func removeMigrationKey(mapping *yaml.Node, key string) {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			mapping.Content = append(mapping.Content[:i], mapping.Content[i+2:]...)
			return
		}
	}
}

// Patch only changed typed host fields; retain comments and untouched YAML.
func patchHostYAML(current, before, after *yaml.Node) error {
	if reflect.DeepEqual(before, after) {
		return nil
	}
	if current == nil {
		return errors.New("missing authored field")
	}
	if before.Kind == yaml.MappingNode && after.Kind == yaml.MappingNode && current.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(before.Content); i += 2 {
			key := before.Content[i].Value
			_, next := migrationMap(after, key)
			if next == nil {
				removeMigrationKey(current, key)
			}
		}
		for i := 0; i+1 < len(after.Content); i += 2 {
			key := after.Content[i].Value
			_, old := migrationMap(before, key)
			_, at := migrationMap(current, key)
			if old == nil && at == nil {
				current.Content = append(current.Content, after.Content[i], after.Content[i+1])
				continue
			}
			if old == nil {
				old = at
			}
			if err := patchHostYAML(at, old, after.Content[i+1]); err != nil {
				return err
			}
		}
		return nil
	}
	if current.Kind == yaml.ScalarNode && after.Kind == yaml.ScalarNode {
		current.Value, current.Tag = after.Value, after.Tag
		return nil
	}
	head, line, foot := current.HeadComment, current.LineComment, current.FootComment
	*current = *after
	current.HeadComment, current.LineComment, current.FootComment = head, line, foot
	return nil
}

func (m *migrationYAML) patchRoutes(old, next *inventory.Root, changes []Rename) error {
	if reflect.DeepEqual(old.Routes, next.Routes) || len(old.Routes) == 0 && len(next.Routes) == 0 {
		return nil
	}
	file, err := m.file(inventory.RoutesFilename)
	if err != nil {
		return err
	}
	_, routes := migrationMap(migrationRoot(&file.doc), inventory.YAMLKey("routesFile.Routes"))
	newNameOf := migrationRouteNames(changes)
	if err := renameRouteScopes(file, routes, old, newNameOf); err != nil {
		return err
	}
	for oldName := range old.Routes {
		newName := newNameOf(oldName)
		if _, ok := next.Routes[newName]; !ok {
			return fmt.Errorf("route %q missing from target", newName)
		}
		if err := moveMigrationRoute(file, routes, oldName, newName); err != nil {
			return err
		}
	}
	dropEmptyRouteScopes(file, routes)
	return nil
}

// migrationRouteNames maps an old route name to its new one. changes are
// final names, scoped routes of a renamed node included; any other route
// keeps its name.
func migrationRouteNames(changes []Rename) func(string) string {
	renamed := map[string]string{}
	for _, change := range changes {
		renamed[change.From] = change.To
	}
	return func(oldName string) string { return cmp.Or(renamed[oldName], oldName) }
}

func routeDestination(oldName, explicit string, nodeRename map[string]string) string {
	name := cmp.Or(explicit, oldName)
	scope, local := inventory.RouteScope(name)
	if newScope := nodeRename[scope]; newScope != "" {
		return inventory.QualifiedID(newScope, local)
	}
	return name
}

// renameRouteScopes renames a scope key in place when every route under
// it moves to one new scope not already written, so the file keeps its
// order.
func renameRouteScopes(file *migrationYAMLFile, routes *yaml.Node, old *inventory.Root, newNameOf func(string) string) error {
	moves := map[string]map[string]bool{}
	for oldName := range old.Routes {
		from, _ := inventory.RouteScope(oldName)
		to, _ := inventory.RouteScope(newNameOf(oldName))
		if moves[from] == nil {
			moves[from] = map[string]bool{}
		}
		moves[from][to] = true
	}
	for from, tos := range moves {
		if from == "" || len(tos) != 1 {
			continue
		}
		for to := range tos {
			if to == from || to == "" {
				continue
			}
			if key, _ := migrationMap(routes, to); key != nil {
				continue
			}
			key, _ := migrationMap(routes, from)
			changed, err := migrationScalar(key, from, to, inventory.RoutesFilename+": scope key")
			if err != nil {
				return err
			}
			file.changed = file.changed || changed
		}
	}
	return nil
}

// moveMigrationRoute renames one route's key and, when its scope changed,
// moves the pair under the new scope.
func moveMigrationRoute(file *migrationYAMLFile, routes *yaml.Node, oldName, newName string) error {
	oldScope, oldLocal := inventory.RouteScope(oldName)
	newScope, newLocal := inventory.RouteScope(newName)
	// Where the route is written now: under its old scope's key, or the
	// new one when the whole scope was renamed above.
	parent := routes
	if oldScope != "" {
		_, parent = migrationMap(routes, oldScope)
		if parent == nil {
			_, parent = migrationMap(routes, newScope)
		}
	}
	key, route := migrationMap(parent, oldLocal)
	if key == nil {
		return fmt.Errorf("%s: route %q was not found", inventory.RoutesFilename, oldName)
	}
	changed, err := migrationScalar(key, oldLocal, newLocal, inventory.RoutesFilename+": route key")
	if err != nil {
		return err
	}
	file.changed = file.changed || changed
	if newScope == oldScope || parent == migrationScopeNode(routes, newScope) {
		return nil
	}
	// Moved to another scope: take the pair out and write it there.
	for i := 0; i+1 < len(parent.Content); i += 2 {
		if parent.Content[i] == key {
			parent.Content = append(parent.Content[:i], parent.Content[i+2:]...)
			break
		}
	}
	dest := migrationScopeNode(routes, newScope)
	if dest == nil {
		dest = &yaml.Node{Kind: yaml.MappingNode}
		routes.Content = append(routes.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: newScope}, dest)
	}
	dest.Content = append(dest.Content, key, route)
	file.changed = true
	return nil
}

// dropEmptyRouteScopes removes a scope left with no routes.
func dropEmptyRouteScopes(file *migrationYAMLFile, routes *yaml.Node) {
	for i := 0; i+1 < len(routes.Content); {
		v := routes.Content[i+1]
		if v.Kind == yaml.MappingNode && len(v.Content) == 0 {
			routes.Content = append(routes.Content[:i], routes.Content[i+2:]...)
			file.changed = true
			continue
		}
		i += 2
	}
}

// migrationScopeNode is the mapping routes are written in for a scope: the
// routes mapping itself for the top level.
func migrationScopeNode(routes *yaml.Node, scope string) *yaml.Node {
	if scope == "" {
		return routes
	}
	_, v := migrationMap(routes, scope)
	return v
}

type migrationFileMoves map[string]string

func migrationNodeFileMoves(before, after *inventory.Root) migrationFileMoves {
	moves := migrationFileMoves{}
	for i, old := range before.Nodes {
		if i >= len(after.Nodes) {
			break
		}
		next := after.Nodes[i]
		if old.Path == next.Path {
			continue
		}
		moves[old.Path] = next.Path
		for _, inst := range old.Instances {
			if dest := inventory.MovedProgramPath(inst.Path, old.Path, next.Path); inst.Path != dest {
				moves[inst.Path] = dest
			}
		}
		for _, override := range old.Overrides {
			if dest := inventory.MovedProgramPath(override.Path, old.Path, next.Path); override.Path != dest {
				moves[override.Path] = dest
			}
		}
	}
	return moves
}

func (moved migrationFileMoves) source(path string) string {
	for from, to := range moved {
		if to == path {
			return from
		}
	}
	return path
}

func buildMigrationEdits(root string, before, after engine.Loaded, changes []resolve.Change, routes []Rename) ([]migrationEdit, error) {
	m := migrationYAML{root: root, files: map[string]*migrationYAMLFile{}}
	afterPath := migrationNodeFileMoves(before.Inv, after.Inv)
	// References first, while every key on their paths is as written. The
	// host writer flattens merged hosts, so references in hosts.yaml follow
	// it, finding the values it already wrote.
	for _, c := range changes {
		if c.File == inventory.HostsFilename {
			continue
		}
		if err := m.applyChange(c, afterPath); err != nil {
			return nil, err
		}
	}
	if err := m.patchNodes(before.Inv, after.Inv); err != nil {
		return nil, err
	}
	if err := m.patchNetworks(before.Inv, after.Inv); err != nil {
		return nil, err
	}
	if err := m.patchHosts(before.Inv, after.Inv); err != nil {
		return nil, err
	}
	if err := m.patchRoutes(before.Inv, after.Inv, routes); err != nil {
		return nil, err
	}
	for _, c := range changes {
		if c.File != inventory.HostsFilename {
			continue
		}
		if err := m.applyChange(c, afterPath); err != nil {
			return nil, err
		}
	}
	var edits []migrationEdit
	for path, file := range m.files {
		if !file.changed {
			continue
		}
		if err := checkAnchoredRewrites(path, file); err != nil {
			return nil, err
		}
		data, err := encodeMigrationYAML(file.original, &file.doc)
		if err != nil {
			return nil, fmt.Errorf("encoding %s: %w", path, err)
		}
		if bytes.Equal(data, file.original) {
			continue
		}
		edits = append(edits, migrationEdit{path: path, original: file.original, replaced: data, mode: file.mode})
	}
	for from, to := range afterPath {
		found := false
		for i := range edits {
			if edits[i].path == from {
				edits[i].moveTo, found = to, true
			}
		}
		if !found {
			file, err := m.file(from)
			if err != nil {
				return nil, err
			}
			edits = append(edits, migrationEdit{path: from, original: file.original, replaced: file.original, mode: file.mode, moveTo: to})
		}
	}
	slices.SortFunc(edits, func(a, b migrationEdit) int { return cmp.Compare(a.path, b.path) })
	return edits, nil
}
