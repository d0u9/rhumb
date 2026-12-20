// Package logging owns literal container logging settings shared by inventory,
// service defaults and the bundle manifest.
package logging

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"gopkg.in/yaml.v3"
)

// Logging is a complete driver configuration, replaced as a unit.
type Logging struct {
	Driver  string            `yaml:"driver"`
	Options map[string]string `yaml:"options,omitempty"`
}

// Parse checks a declaration and normalizes its scalar options to strings.
// The input can be a YAML node, an untyped deploy value or a typed Logging.
func Parse(value any) (*Logging, error) {
	if node, ok := value.(*yaml.Node); ok {
		if err := node.Decode(&value); err != nil {
			return nil, err
		}
	}
	result, typed := value.(*Logging)
	if !typed {
		fields, ok := value.(map[string]any)
		if !ok {
			return nil, errors.New("logging must be a mapping")
		}
		for _, key := range slices.Sorted(maps.Keys(fields)) {
			if key != "driver" && key != "options" {
				return nil, fmt.Errorf("logging: unknown key %q", key)
			}
		}
		driver, _ := fields["driver"].(string)
		result = &Logging{Driver: driver}
		if options, set := fields["options"]; set {
			values, ok := options.(map[string]any)
			if !ok {
				return nil, errors.New("logging.options must be a mapping")
			}
			result.Options = make(map[string]string, len(values))
			for _, key := range slices.Sorted(maps.Keys(values)) {
				var scalar yaml.Node
				if err := scalar.Encode(values[key]); err != nil {
					return nil, err
				}
				if values[key] == nil || scalar.Kind != yaml.ScalarNode {
					return nil, fmt.Errorf("logging.options.%s must be a non-null scalar", key)
				}
				result.Options[key] = scalar.Value
			}
		}
	}
	if result == nil || result.Driver == "" {
		return nil, errors.New("logging.driver must be a nonempty string")
	}
	return result, nil
}

// Clone returns an independent copy for the exported manifest.
func (l *Logging) Clone() *Logging {
	if l == nil {
		return nil
	}
	copy := *l
	copy.Options = maps.Clone(l.Options)
	return &copy
}

func (l *Logging) UnmarshalYAML(node *yaml.Node) error {
	parsed, err := Parse(node)
	if err != nil {
		return err
	}
	*l = *parsed
	return nil
}
