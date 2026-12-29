// Package argv decodes literal argument lists shared by service and bundle files.
package argv

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// List is arguments as written, and may be empty.
type List []string

// Program is a program and its arguments as written, so it names one.
type Program []string

const notList = "must be a list of strings"

func (l *List) UnmarshalYAML(n *yaml.Node) error {
	args, err := decode(n)
	if err != nil {
		return err
	}
	*l = args
	return nil
}

func (p *Program) UnmarshalYAML(n *yaml.Node) error {
	args, err := decode(n)
	if err != nil {
		return err
	}
	if len(args) == 0 || args[0] == "" {
		return fmt.Errorf("line %d: a program must be named first", n.Line)
	}
	*p = args
	return nil
}

// decode names the line in what it refuses: a node does not know its key.
func decode(n *yaml.Node) ([]string, error) {
	if n.Kind != yaml.SequenceNode {
		return nil, fmt.Errorf("line %d: arguments %s", n.Line, notList)
	}
	args := make([]string, 0, len(n.Content))
	for _, arg := range n.Content {
		line := arg.Line
		if arg.Kind == yaml.AliasNode {
			arg = arg.Alias
		}
		if arg.Kind != yaml.ScalarNode || arg.ShortTag() != "!!str" {
			return nil, fmt.Errorf("line %d: arguments must be strings", line)
		}
		if strings.ContainsRune(arg.Value, 0) {
			return nil, fmt.Errorf("line %d: arguments cannot contain NUL", line)
		}
		args = append(args, arg.Value)
	}
	return args, nil
}

// RejectNull refuses the first of keys written with a null value. The YAML
// decoder skips custom field unmarshalling for one, which would read as a key
// that is not written.
func RejectNull(decode func(any) error, keys ...string) error {
	var written map[string]yaml.Node
	if err := decode(&written); err != nil {
		return err
	}
	for _, key := range keys {
		if n, set := written[key]; set && n.ShortTag() == "!!null" {
			return fmt.Errorf("line %d: %s %s", n.Line, key, notList)
		}
	}
	return nil
}
