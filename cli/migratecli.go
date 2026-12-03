package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/d0u9/rhumb/migrate"
)

// Migrate parses the embedding entry point's flags and wires confirmation and output.
func Migrate(in io.Reader, out io.Writer, args []string, flags Flags, s Settings) error {
	applying := flags.Bool("apply")
	if applying && (len(args) != 1 || args[0] != "node" || flags.String("node") == "") {
		return errors.New("apply needs a migration plan with a source node")
	}
	if !applying && flags.Bool("yes") {
		return errors.New("confirmation given without apply")
	}
	if len(args) != 1 || args[0] != "node" {
		return errors.New("usage: rhumb migrate node [--node from=<old>,to=<new> --network ... --instance ... --route ... --published ...]")
	}
	if s.Root == "" {
		return errors.New("no generator root given")
	}
	if flags.String("node") == "" {
		return errors.New("migration plan names no source node")
	}
	o := migrate.Options{Root: s.Root, Secrets: s.Secrets, Scenario: flags.String("scenario"), ExpectedInputs: flags.String("expected-inputs")}
	var err error
	o.Node.From, o.Node.To, err = parseNodeChange(flags.String("node"))
	if err != nil {
		return err
	}
	if o.Networks, err = parseNetworkChanges(flags.String("network")); err != nil {
		return err
	}
	if o.Instances, err = parseInstanceChanges(flags.String("instance")); err != nil {
		return err
	}
	if o.Routes, err = parseRouteChanges(flags.String("route")); err != nil {
		return err
	}
	if o.Published, err = parsePublishedChanges(flags.String("published")); err != nil {
		return err
	}
	if o.Hosts, err = parseHostChanges(flags.String("host-edit")); err != nil {
		return err
	}
	if in == nil {
		in = strings.NewReader("")
	}
	o.Confirm = func(prompt string) (bool, error) { return Confirm(in, out, prompt) }
	if flags.Bool("yes") {
		o.Confirm = func(string) (bool, error) { return true, nil }
	}
	if applying {
		return migrate.Apply(out, o)
	}
	return migrate.Snapshot(out, o, nil)
}

func parseNodeChange(spec string) (string, string, error) {
	fields := map[string]string{}
	for _, part := range strings.Split(spec, ",") {
		key, value, ok := strings.Cut(part, "=")
		if !ok || value == "" || (key != "from" && key != "to") || fields[key] != "" {
			return "", "", errors.New("--node: want from=<old>,to=<new>")
		}
		fields[key] = value
	}
	if fields["from"] == "" || fields["to"] == "" {
		return "", "", errors.New("--node: want from=<old>,to=<new>")
	}
	return fields["from"], fields["to"], nil
}

// renames decodes flag's JSON list of from=<old>,to=<new> specs. check
// checks the flag syntax before the migration package validates the set.
func renames(flag, encoded string, check func(r *migrate.Rename, spec string) error) ([]migrate.Rename, error) {
	if encoded == "" {
		return nil, nil
	}
	var specs []string
	if err := json.Unmarshal([]byte(encoded), &specs); err != nil {
		return nil, fmt.Errorf("--%s values: %w", flag, err)
	}
	var changes []migrate.Rename
	for _, spec := range specs {
		fields := map[string]string{}
		for _, part := range strings.Split(spec, ",") {
			key, value, ok := strings.Cut(part, "=")
			if !ok || value == "" || (key != "from" && key != "to") || fields[key] != "" {
				return nil, fmt.Errorf("--%s %q: want from=<old>,to=<new>", flag, spec)
			}
			fields[key] = value
		}
		r := migrate.Rename{From: fields["from"], To: fields["to"]}
		if err := check(&r, spec); err != nil {
			return nil, err
		}
		changes = append(changes, r)
	}
	return changes, nil
}

func parseNetworkChanges(encoded string) ([]migrate.Rename, error) {
	return renames("network", encoded, func(r *migrate.Rename, spec string) error {
		if r.From == "" || r.To == "" {
			return fmt.Errorf("--network %q: give from and to", spec)
		}
		return nil
	})
}

func parseInstanceChanges(encoded string) ([]migrate.Rename, error) {
	return renames("instance", encoded, func(r *migrate.Rename, spec string) error {
		if r.From == "" || r.To == "" {
			return fmt.Errorf("--instance %q: want from=<old>,to=<new>", spec)
		}
		return nil
	})
}

func parseRouteChanges(encoded string) ([]migrate.Rename, error) {
	return renames("route", encoded, func(r *migrate.Rename, spec string) error {
		if r.From == "" || r.To == "" {
			return fmt.Errorf("--route %q: want from=<old>,to=<new>", spec)
		}
		return nil
	})
}

func parsePublishedChanges(encoded string) ([]migrate.PublishedChange, error) {
	if encoded == "" {
		return nil, nil
	}
	var specs []string
	if err := json.Unmarshal([]byte(encoded), &specs); err != nil {
		return nil, fmt.Errorf("--published values: %w", err)
	}
	var changes []migrate.PublishedChange
	for _, spec := range specs {
		fields := map[string]string{}
		for _, part := range strings.Split(spec, ",") {
			key, value, ok := strings.Cut(part, "=")
			if !ok || value == "" || (key != "instance" && key != "port" && key != "to") || fields[key] != "" {
				return nil, fmt.Errorf("--published %q: want instance=<id>,port=<name>,to=<hostname>", spec)
			}
			fields[key] = value
		}
		changes = append(changes, migrate.PublishedChange{Instance: fields["instance"], Port: fields["port"], To: fields["to"]})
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
