package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/inventory"
)

// dnsCommand exports one network's desired records without contacting a DNS provider.
func dnsCommand(in io.Reader, out io.Writer, args []string, flags Flags, global Settings) error {
	if len(args) != 1 {
		return errors.New("give one network: dns <network>")
	}
	l, err := LoadValid(global)
	if err != nil {
		return err
	}
	if _, ok := l.Inv.NetworkInfo[args[0]]; !ok {
		return fmt.Errorf("network %q is not declared in networks.yaml", args[0])
	}
	domain := flags.String("domain")
	if _, given := flags.values["domain"]; given && !inventory.ValidDNSName(domain) {
		return fmt.Errorf("invalid DNS domain %q", domain)
	}
	records := l.Derived.DNSRecords(args[0], domain)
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
