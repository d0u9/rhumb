package migrate

import (
	"fmt"
	"strconv"
	"strings"

	yaml "gopkg.in/yaml.v3"

	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

// applyChange writes one rewritten reference into its file. moved maps a
// node file a rename moves to the path it is read from.
func (m *migrationYAML) applyChange(c resolve.Change, moved map[string]string) error {
	if c.File == "" {
		return nil
	}
	path := c.File
	for from, to := range moved {
		if to == path {
			path = from
		}
	}
	file, err := m.file(path)
	if err != nil {
		return err
	}
	where := path + ": " + strings.Join(c.Path, ".")
	node := migrationRoot(&file.doc)
	last := len(c.Path) - 1
	for _, segment := range c.Path[:last] {
		if node = migrationStep(node, segment); node == nil {
			return fmt.Errorf("%s was not found", where)
		}
	}
	target := migrationStep(node, c.Path[last])
	if c.Key {
		target, _ = migrationMap(node, c.Path[last])
		if target == nil {
			// The host writer may have renamed the key already.
			target, _ = migrationMap(node, c.New)
		}
	}
	changed, err := migrationReference(target, c.Old, c.New, where)
	file.changed = file.changed || changed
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
	if node == nil || node.Kind != yaml.ScalarNode {
		return false, fmt.Errorf("stale migration field %s: expected %q", where, old)
	}
	_, local, _ := strings.Cut(old, inventory.QualifiedSep)
	_, nextLocal, _ := strings.Cut(next, inventory.QualifiedSep)
	switch node.Value {
	case old:
		node.Value = next
	case next:
		return false, nil
	default:
		if strings.Contains(node.Value, inventory.QualifiedSep) || node.Value != local {
			return false, fmt.Errorf("stale migration field %s: expected %q", where, old)
		}
		node.Value = nextLocal
	}
	return true, nil
}
