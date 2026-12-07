// Package argv decodes literal argument lists shared by service and bundle files.
package argv

import (
	"errors"
	"strings"

	"gopkg.in/yaml.v3"
)

type List []string

var errList = errors.New("command must be a list of strings")

func (l *List) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.SequenceNode {
		return errList
	}
	args := make(List, 0, len(n.Content))
	for _, arg := range n.Content {
		if arg.Kind == yaml.AliasNode {
			arg = arg.Alias
		}
		if arg.Kind != yaml.ScalarNode || arg.ShortTag() != "!!str" {
			return errors.New("command arguments must be strings")
		}
		if strings.ContainsRune(arg.Value, 0) {
			return errors.New("command arguments cannot contain NUL")
		}
		args = append(args, arg.Value)
	}
	*l = args
	return nil
}

// RejectNull handles an unset destination. The YAML decoder skips custom
// field unmarshalling for null values.
func RejectNull(decode func(any) error) error {
	var keys map[string]yaml.Node
	if err := decode(&keys); err != nil {
		return err
	}
	if _, set := keys["command"]; set {
		return errList
	}
	return nil
}
