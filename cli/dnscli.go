package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
	"github.com/d0u9/rhumb/validate"
)

// DNS exports one network's desired records without contacting a DNS provider.
func DNS(in io.Reader, out io.Writer, args []string, flags map[string]string, global Settings) error {
	if len(args) != 1 {
		return errors.New("give one network: dns <network>")
	}
	if global.Root == "" {
		return errors.New("no generator root given")
	}
	l, err := engine.Load(global.Root)
	if err != nil {
		return err
	}
	if _, ok := l.Inv.NetworkInfo[args[0]]; !ok {
		return fmt.Errorf("network %q is not declared in networks.yaml", args[0])
	}
	if broken := inventory.BrokenFiles(l.Inv); len(broken) > 0 {
		return fmt.Errorf("invalid inventory: %s", broken[0])
	}
	if issues := validate.Validate(l.Resolved, l.Manifests, l.Exports, l.Derived, nil); len(issues) > 0 {
		return fmt.Errorf("invalid inventory: %s", issues[0].Message)
	}
	tables, issues := derive.Names(l.Resolved, func(id string) bool {
		inst, _, ok := derive.ProgramAt(l.Resolved, id, resolve.IncludeBroken)
		if !ok {
			return false
		}
		m := l.Manifests[inst.Service]
		return m.FansOut() && m.DispatchesBy() == confgen.DispatchName
	})
	if len(issues) > 0 {
		return fmt.Errorf("invalid DNS: %s", issues[0])
	}
	records := tables[args[0]]
	if records == nil {
		records = []derive.Name{}
	}
	result := struct {
		Network string        `json:"network"`
		Records []derive.Name `json:"records"`
	}{args[0], records}
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return err
	}
	_, err = out.Write(append(data, '\n'))
	return err
}
