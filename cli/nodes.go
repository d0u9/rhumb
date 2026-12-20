package cli

import (
	"encoding/json"
	"errors"
	"io"

	"github.com/d0u9/rhumb/inventory"
	resolution "github.com/d0u9/rhumb/resolve"
)

type nodeRecord struct {
	ID       string  `json:"id"`
	Group    *string `json:"group"`
	Path     string  `json:"path"`
	Host     *string `json:"host"`
	Platform *string `json:"platform"`
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func nodesCommand(_ io.Reader, out io.Writer, _ io.Writer, args []string, flags Flags, s Settings) error {
	if len(args) != 0 || !flags.Bool("json") {
		return errors.New("usage: rhumb nodes --json [--node ID]")
	}
	l, err := LoadValid(s)
	if err != nil {
		// Loader errors can contain absolute paths and raw YAML values.
		return errors.New("cannot load or validate inventory")
	}
	var nodes []inventory.Node
	if flags.Given("node") {
		id := flags.String("node")
		n, ok := l.Resolved.Node(id, resolution.SkipBroken)
		if !ok {
			return errors.New("unknown node")
		}
		nodes = []inventory.Node{n}
	} else {
		nodes = l.Resolved.Nodes()
	}
	result := make([]nodeRecord, 0, len(nodes))
	for _, n := range nodes {
		result = append(result, nodeRecord{n.ID, optionalString(n.Group), n.Path, optionalString(n.Host), optionalString(n.Platform)})
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(struct {
		Nodes []nodeRecord `json:"nodes"`
	}{result})
}
