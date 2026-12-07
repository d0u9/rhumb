package migrate

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	yaml "gopkg.in/yaml.v3"

	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

// applyChange writes one rewritten reference into its file. moved maps a
// node file a rename moves to the path it is read from.
func (m *migrationYAML) applyChange(c resolve.Change, moved migrationFileMoves) error {
	if c.File == "" {
		return nil
	}
	path := moved.source(c.File)
	file, err := m.file(path)
	if err != nil {
		return err
	}
	where := path + ": " + strings.Join(c.Path, ".")
	node := migrationRoot(&file.doc)
	last := len(c.Path) - 1
	for _, segment := range c.Path[:last] {
		var err error
		node, err = file.editableStep(node, segment)
		if err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
		if node == nil {
			if c.Defaulted {
				return nil
			}
			return fmt.Errorf("%s was not found", where)
		}
	}
	var target *yaml.Node
	if c.Key {
		target, _ = migrationMap(node, c.Path[last])
		if target == nil {
			// The host writer may have renamed the key already.
			target, _ = migrationMap(node, c.New)
		}
	} else {
		target, err = file.editableStep(node, c.Path[last])
		if err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
	}
	if target == nil && c.Defaulted && len(node.Content) == 0 {
		return nil
	}
	if target != nil && target.Anchor != "" && target.Kind == yaml.ScalarNode && target.Value == c.Old {
		file.anchored = append(file.anchored, target)
	}
	changed, err := migrationReference(target, c.Old, c.New, where)
	file.changed = file.changed || changed
	return err
}

// editableStep creates a local override for an inherited field so an
// edit cannot change other users of the same YAML mapping.
func (file *migrationYAMLFile) editableStep(node *yaml.Node, segment string) (*yaml.Node, error) {
	if node.Kind == yaml.AliasNode {
		local, err := cloneMigrationYAML(node, map[*yaml.Node]bool{})
		if err != nil {
			return nil, err
		}
		*node = *local
		file.changed = true
	}
	if v := migrationStep(node, segment); v != nil || node.Kind != yaml.MappingNode {
		return v, nil
	}
	var effective map[string]yaml.Node
	if err := node.Decode(&effective); err != nil {
		return nil, err
	}
	inherited, ok := effective[segment]
	if !ok {
		return nil, nil
	}
	value, err := cloneMigrationYAML(&inherited, map[*yaml.Node]bool{})
	if err != nil {
		return nil, err
	}
	key := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: segment}
	node.Content = append(node.Content, key, value)
	file.changed = true
	return value, nil
}

// checkAnchoredRewrites refuses a file in which a rewritten reference was an
// anchored value that an alias still uses. Every alias that is itself a
// reference was expanded when it was rewritten, so one left is some other
// field, which would silently take the new name too.
func checkAnchoredRewrites(path string, file *migrationYAMLFile) error {
	if len(file.anchored) == 0 {
		return nil
	}
	var err error
	var walk func(n *yaml.Node)
	walk = func(n *yaml.Node) {
		if n.Kind == yaml.AliasNode && slices.Contains(file.anchored, n.Alias) && err == nil {
			err = fmt.Errorf("%s: line %d: alias *%s names a value the migration renames; replace the anchor and its aliases by hand first", path, n.Line, n.Alias.Anchor)
		}
		for _, child := range n.Content {
			walk(child)
		}
	}
	walk(&file.doc)
	return err
}

// migrationStep is the node one path segment below node: a mapping key, a
// sequence index "[i]", or the instance inventory.InstanceLocator names.
func migrationStep(node *yaml.Node, segment string) *yaml.Node {
	if node == nil {
		return nil
	}
	if id, ok := strings.CutPrefix(segment, inventory.InstanceLocator("")); ok {
		idKey := inventory.YAMLKey("Program.Name")
		if node.Kind == yaml.MappingNode {
			if _, v := migrationMap(node, idKey); v != nil && v.Value == id {
				return node
			}
			return nil
		}
		for _, candidate := range node.Content {
			if _, v := migrationMap(candidate, idKey); v != nil && v.Value == id {
				return candidate
			}
		}
		return nil
	}
	if inner, ok := strings.CutPrefix(segment, "["); ok {
		i, err := strconv.Atoi(strings.TrimSuffix(inner, "]"))
		if err != nil || node.Kind != yaml.SequenceNode || i >= len(node.Content) {
			return nil
		}
		return node.Content[i]
	}
	_, v := migrationMap(node, segment)
	return v
}

// migrationReference rewrites a scalar from old to new. An instance written
// relative to its own node keeps that form. A value already new was written
// by the host writer.
func migrationReference(node *yaml.Node, old, next, where string) (bool, error) {
	aliased := node != nil && node.Kind == yaml.AliasNode && node.Alias != nil && node.Alias.Kind == yaml.ScalarNode
	if aliased {
		value := *node.Alias
		value.Anchor = ""
		value.Line, value.Column = node.Line, node.Column
		value.HeadComment, value.LineComment, value.FootComment = node.HeadComment, node.LineComment, node.FootComment
		*node = value
	}
	if node == nil || node.Kind != yaml.ScalarNode {
		return false, fmt.Errorf("stale migration field %s: expected %q", where, old)
	}
	_, local, _ := strings.Cut(old, inventory.QualifiedSep)
	_, nextLocal, _ := strings.Cut(next, inventory.QualifiedSep)
	switch node.Value {
	case old:
		node.Value = next
	case next:
		return aliased, nil
	default:
		if strings.Contains(node.Value, inventory.QualifiedSep) || node.Value != local {
			return false, fmt.Errorf("stale migration field %s: expected %q", where, old)
		}
		node.Value = nextLocal
	}
	node.Tag = "!!str"
	return true, nil
}
