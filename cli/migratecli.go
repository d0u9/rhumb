package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/migrate"
)

// migrateNode runs `rhumb migrate node`: it reports, or with --apply applies,
// the migration plan its flags give.
func migrateNode(in io.Reader, out io.Writer, _ io.Writer, args []string, flags Flags, s Settings) error {
	applying := flags.Bool("apply")
	if len(args) != 0 {
		return errors.New("usage: rhumb migrate node [--node from=<old>,to=<new> --network ... --instance ... --route ... --published ...]")
	}
	if applying && flags.String("node") == "" {
		return errors.New("apply needs a migration plan with a source node")
	}
	if !applying && flags.Bool("yes") {
		return errors.New("confirmation given without apply")
	}
	if s.Root == "" {
		return errors.New("no generator root given")
	}
	if flags.String("node") == "" {
		return errors.New("migration plan names no source node")
	}
	o, err := migrationPlan(flags)
	if err != nil {
		return err
	}
	o.Root, o.Secrets = s.Root, s.Secrets
	if in == nil {
		in = strings.NewReader("")
	}
	o.Confirm = func(prompt string) (bool, error) { return Confirm(in, out, prompt, "--yes") }
	if flags.Bool("yes") {
		o.Confirm = func(string) (bool, error) { return true, nil }
	}
	if applying {
		return migrate.Apply(out, o)
	}
	return migrate.Snapshot(out, o, nil)
}

// migrationPlan reads the plan the flags give.
func migrationPlan(flags Flags) (migrate.Options, error) {
	o := migrate.Options{Scenario: flags.String("scenario")}
	node, err := parseSpec("node", flags.String("node"), "from", "to")
	if err != nil {
		return o, err
	}
	if node["from"] == "" || node["to"] == "" {
		return o, errors.New("--node: want from=<old>,to=<new>")
	}
	o.Node.From, o.Node.To = node["from"], node["to"]
	if o.Networks, err = renames("network", flags.List("network")); err != nil {
		return o, err
	}
	if o.Instances, err = renames("instance", flags.List("instance")); err != nil {
		return o, err
	}
	if o.Routes, err = renames("route", flags.List("route")); err != nil {
		return o, err
	}
	for _, spec := range flags.List("published") {
		f, err := parseSpec("published", spec, "instance", "port", "from", "to")
		if err != nil {
			return o, err
		}
		o.Published = append(o.Published, migrate.PublishedChange{Instance: f["instance"], Port: f["port"], To: f["to"], From: f["from"]})
	}
	o.Hosts, err = parseHostChanges(flags.String("host-edit"))
	return o, err
}

// parseSpec reads a comma-separated list of key=value pairs, each key one of
// keys and given at most once.
func parseSpec(flag, spec string, keys ...string) (map[string]string, error) {
	fields := map[string]string{}
	for _, part := range strings.Split(spec, ",") {
		key, value, ok := strings.Cut(part, "=")
		if !ok || value == "" || !slices.Contains(keys, key) || fields[key] != "" {
			return nil, fmt.Errorf("--%s %q: want %s", flag, spec, strings.Join(keys, "=<...>,")+"=<...>")
		}
		fields[key] = value
	}
	return fields, nil
}

// renames reads each from=<old>,to=<new> spec given for flag.
func renames(flag string, specs []string) ([]migrate.Rename, error) {
	var changes []migrate.Rename
	for _, spec := range specs {
		f, err := parseSpec(flag, spec, "from", "to")
		if err != nil {
			return nil, err
		}
		if f["from"] == "" || f["to"] == "" {
			return nil, fmt.Errorf("--%s %q: give from and to", flag, spec)
		}
		changes = append(changes, migrate.Rename{From: f["from"], To: f["to"]})
	}
	return changes, nil
}

func parseHostChanges(raw string) ([]migrate.HostChange, error) {
	if raw == "" {
		return nil, nil
	}
	var changes []migrate.HostChange
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&changes); err != nil {
		return nil, fmt.Errorf("host edits: %w", err)
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return nil, errors.New("host edits must contain one JSON array")
	}
	return changes, nil
}
