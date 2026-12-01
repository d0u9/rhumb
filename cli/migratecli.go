package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/migrate"
)

// Migrate parses the embedding entry point's flags and wires confirmation and output.
func Migrate(in io.Reader, out io.Writer, args []string, flags map[string]string, s Settings) error {
	applying := flags["apply"] == "true"
	if applying && (len(args) != 1 || args[0] != "node" || flags["node"] == "") {
		return errors.New("apply needs a migration plan with a source node")
	}
	if !applying && flags["yes"] == "true" {
		return errors.New("confirmation given without apply")
	}
	if len(args) != 1 || args[0] != "node" {
		return errors.New("usage: rhumb migrate node [--node from=<old>,to=<new> --network ... --instance ... --route ... --published ...]")
	}
	if s.Root == "" {
		return errors.New("no generator root given")
	}
	if flags["node"] == "" {
		return errors.New("migration plan names no source node")
	}
	o := migrate.Options{Root: s.Root, Secrets: s.Secrets, Scenario: flags["scenario"], ExpectedInputs: flags["expected-inputs"]}
	var err error
	o.Node.From, o.Node.To, err = parseNodeChange(flags["node"])
	if err != nil {
		return err
	}
	if o.Networks, err = parseNetworkChanges(flags["network"]); err != nil {
		return err
	}
	if o.Instances, err = parseInstanceChanges(flags["instance"]); err != nil {
		return err
	}
	if o.Routes, err = parseRouteChanges(flags["route"]); err != nil {
		return err
	}
	if o.Published, err = parsePublishedChanges(flags["published"]); err != nil {
		return err
	}
	if o.Hosts, err = parseHostChanges(flags["host-edit"]); err != nil {
		return err
	}
	if in == nil {
		in = strings.NewReader("")
	}
	o.Confirm = func(prompt string) (bool, error) { return Confirm(in, out, prompt) }
	if flags["yes"] == "true" {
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
// vets one change and may rewrite its To; a name given twice on either
// side is refused, and with dropSame a change to the same name is left out.
func renames(flag, encoded string, dropSame bool, check func(r *migrate.Rename, spec string) error) ([]migrate.Rename, error) {
	if encoded == "" {
		return nil, nil
	}
	var specs []string
	if err := json.Unmarshal([]byte(encoded), &specs); err != nil {
		return nil, fmt.Errorf("--%s values: %w", flag, err)
	}
	var changes []migrate.Rename
	fromSeen, toSeen := map[string]bool{}, map[string]bool{}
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
		if fromSeen[r.From] || toSeen[r.To] {
			return nil, fmt.Errorf("--%s %q: %s given more than once", flag, spec, flag)
		}
		fromSeen[r.From], toSeen[r.To] = true, true
		if !dropSame || r.From != r.To {
			changes = append(changes, r)
		}
	}
	return changes, nil
}

func parseNetworkChanges(encoded string) ([]migrate.Rename, error) {
	return renames("network", encoded, false, func(r *migrate.Rename, spec string) error {
		if r.From == "" || r.To == "" {
			return fmt.Errorf("--network %q: give from and to", spec)
		}
		return nil
	})
}

func parseInstanceChanges(encoded string) ([]migrate.Rename, error) {
	return renames("instance", encoded, true, func(r *migrate.Rename, spec string) error {
		if r.From == "" || r.To == "" || strings.ContainsAny(r.To, "/:\\") {
			return fmt.Errorf("--instance %q: want from=<old>,to=<new> with a plain instance ID", spec)
		}
		return nil
	})
}

func parseRouteChanges(encoded string) ([]migrate.Rename, error) {
	return renames("route", encoded, true, func(r *migrate.Rename, spec string) error {
		if r.From == "" || r.To == "" || strings.ContainsAny(r.To, ":\\") || strings.Count(r.To, inventory.QualifiedSep) > 1 {
			return fmt.Errorf("--route %q: want from=<old>,to=<new> with a route name, or <scope>/<name> to move it", spec)
		}
		r.To = r.Target()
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
	seen := map[string]bool{}
	for _, spec := range specs {
		fields := map[string]string{}
		for _, part := range strings.Split(spec, ",") {
			key, value, ok := strings.Cut(part, "=")
			if !ok || value == "" || (key != "instance" && key != "port" && key != "to") || fields[key] != "" {
				return nil, fmt.Errorf("--published %q: want instance=<id>,port=<name>,to=<hostname>", spec)
			}
			fields[key] = value
		}
		change := migrate.PublishedChange{Instance: fields["instance"], Port: fields["port"], To: fields["to"]}
		if change.Instance == "" || change.Port == "" || change.To == "" || strings.ContainsAny(change.To, "/:\\") {
			return nil, fmt.Errorf("--published %q: want instance=<id>,port=<name>,to=<bare hostname>", spec)
		}
		if seen[change.Instance+":"+change.Port] {
			return nil, fmt.Errorf("--published %q: port given more than once", spec)
		}
		seen[change.Instance+":"+change.Port] = true
		changes = append(changes, change)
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
	seen := map[string]bool{}
	for _, c := range changes {
		key := c.Kind + "/" + c.Interface + "/" + c.Address + "/" + c.Network
		if seen[key] || c.To == "" || c.From == "" {
			return nil, fmt.Errorf("duplicate or empty host edit %q", key)
		}
		seen[key] = true
		switch c.Kind {
		case "ip":
			if c.Interface == "" || c.Address == "" || c.Network != "" {
				return nil, errors.New("ip edit needs interface and address")
			}
		case "mac":
			if c.Interface == "" || c.Address != "" || c.Network != "" {
				return nil, errors.New("mac edit needs only interface")
			}
		case "endpoint", "target":
			if c.Network == "" || c.Interface != "" || c.Address != "" {
				return nil, errors.New("endpoint edit needs only network")
			}
		default:
			return nil, fmt.Errorf("unknown host edit kind %q", c.Kind)
		}
	}
	return changes, nil
}
