// This file is `rhumb reservations <network>`: what a network's router
// is to be given. See docs/inventory.md#device-network-inventory.
package cli

import (
	"errors"
	"fmt"
	"io"
	"text/tabwriter"
)

func reservationsCommand(in io.Reader, out io.Writer, _ io.Writer, args []string, flags Flags, global Settings) error {
	if len(args) != 1 {
		return errors.New("give one network: reservations <network>")
	}
	l, err := LoadValid(global)
	if err != nil {
		return err
	}
	if _, ok := l.Inv.NetworkInfo[args[0]]; !ok {
		return fmt.Errorf("network %q is not declared in networks.yaml", args[0])
	}
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	for _, r := range l.Derived.Reservations(args[0]) {
		fmt.Fprintf(w, "%s\t%s\t%s\n", r.Address, r.MAC, r.ID)
	}
	return w.Flush()
}
