// Package migrate plans inventory changes, edits YAML, applies validated plans,
// and reports impact, checklists, DNS, routes and secret changes. It accepts
// ordinary values and writes reports to a caller-supplied writer.
package migrate

import (
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/d0u9/rhumb/inventory"
)

// Rename changes one ID or name: a node, a network, an instance or a route.
type Rename struct{ From, To string }

// Options describes one migration and its local inputs.
type Options struct {
	Root, Secrets  string
	Node           Rename
	Networks       []Rename
	Instances      []Rename
	Routes         []Rename
	Published      []PublishedChange
	Hosts          []HostChange
	Scenario       string
	ExpectedInputs string
	// Confirm approves the prepared preview before any write; nil declines.
	Confirm func(prompt string) (bool, error)
}

// nodeRenames maps the node o renames to its new ID; it is empty when the
// node keeps its ID.
func (o Options) nodeRenames() map[string]string {
	if o.Node.From == o.Node.To {
		return nil
	}
	return map[string]string{o.Node.From: o.Node.To}
}

// scopeRenames is every route scope the plan renames: the node, and each
// network or container network that changes name.
func (o Options) scopeRenames() map[string]string {
	out := map[string]string{}
	maps.Copy(out, o.nodeRenames())
	for _, change := range o.Networks {
		if change.From != change.To {
			out[change.From] = change.To
		}
	}
	return out
}

// normalizeRenames validates the set after applying an optional target transformation.
func normalizeRenames(changes []Rename, dropSame bool, target func(Rename) string, valid func(string) error) ([]Rename, error) {
	var out []Rename
	fromSeen, toSeen := map[string]bool{}, map[string]bool{}
	for _, change := range changes {
		if change.From == "" || change.To == "" {
			return nil, fmt.Errorf("rename needs from and to (got from=%q, to=%q)", change.From, change.To)
		}
		if valid != nil {
			if err := valid(change.To); err != nil {
				return nil, fmt.Errorf("destination %q: %w", change.To, err)
			}
		}
		if target != nil {
			change.To = target(change)
		}
		if fromSeen[change.From] {
			return nil, fmt.Errorf("source %q given more than once", change.From)
		}
		if toSeen[change.To] {
			return nil, fmt.Errorf("destination %q given more than once", change.To)
		}
		fromSeen[change.From], toSeen[change.To] = true, true
		if !dropSame || change.From != change.To {
			out = append(out, change)
		}
	}
	return out, nil
}

func normalizeOptions(o Options) (Options, error) {
	for _, change := range []struct {
		label    string
		names    *[]Rename
		dropSame bool
		target   func(Rename) string
		valid    func(string) error
	}{
		{label: "network", names: &o.Networks},
		{label: "instance", names: &o.Instances, dropSame: true, valid: func(s string) error {
			if strings.ContainsAny(s, "/:\\") {
				return errors.New("want a plain instance ID")
			}
			return nil
		}},
		{label: "route", names: &o.Routes, dropSame: true, target: Rename.Target, valid: func(s string) error {
			if strings.ContainsAny(s, ":\\") || strings.Count(s, inventory.QualifiedSep) > 1 {
				return errors.New("want a route name, or <scope>/<name> to move it")
			}
			return nil
		}},
	} {
		names, err := normalizeRenames(*change.names, change.dropSame, change.target, change.valid)
		if err != nil {
			return Options{}, fmt.Errorf("%s: %w", change.label, err)
		}
		*change.names = names
	}
	if err := checkPublishedChanges(o.Published); err != nil {
		return Options{}, fmt.Errorf("published: %w", err)
	}
	if err := checkHostChanges(o.Hosts); err != nil {
		return Options{}, fmt.Errorf("host edits: %w", err)
	}
	return o, nil
}

// checkPublishedChanges refuses a published change that names no port or a
// name that is not a bare hostname, and a port changed twice.
func checkPublishedChanges(changes []PublishedChange) error {
	seen := map[string]bool{}
	for _, c := range changes {
		if c.Instance == "" || c.Port == "" || c.To == "" || strings.ContainsAny(c.To, "/:\\") {
			return fmt.Errorf("%q: want an instance, a port and a bare hostname", c.key()+"="+c.To)
		}
		if seen[c.key()] {
			return fmt.Errorf("port %q given more than once", c.key())
		}
		seen[c.key()] = true
	}
	return nil
}

// checkHostChanges refuses a host edit its kind does not allow, and a field
// edited twice.
func checkHostChanges(changes []HostChange) error {
	seen := map[string]bool{}
	for _, c := range changes {
		if err := c.check(); err != nil {
			return err
		}
		key := c.Kind + " " + hostChangeTarget(c)
		if seen[key] {
			return fmt.Errorf("%s given more than once", key)
		}
		seen[key] = true
	}
	return nil
}
