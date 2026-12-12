package migrate

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/inventory"
)

// HostChange names an authored field, never a computed node address.
// Kind is ip, mac, endpoint (literal), or target (interface/address reference).
type HostChange struct {
	Kind      string `json:"kind"`
	Interface string `json:"interface,omitempty"`
	Address   string `json:"address,omitempty"`
	Network   string `json:"network,omitempty"`
	From      string `json:"from"`
	To        string `json:"to"`
}

// hostField is one kind of host edit: which of Interface, Address and
// Network locate it, how its authored value reads and is written, and the
// value a written To reads back as.
type hostField struct {
	iface, address, network bool
	read                    func(h inventory.Host, c HostChange) (string, bool)
	write                   func(h *inventory.Host, c HostChange) error
	stored                  func(to string) string
	// source is where the field is written, as diagnostics name it.
	source func(host string, c HostChange) string
}

// hostFields is every kind of host edit: the only list.
var hostFields = map[string]hostField{
	"ip": {iface: true, address: true,
		source: func(host string, c HostChange) string { return inventory.AddressSource(host, c.Interface, c.Address) },
		read: func(h inventory.Host, c HostChange) (string, bool) {
			a, ok := h.Interfaces[c.Interface].Addresses[c.Address]
			return a.IP, ok
		},
		write: func(h *inventory.Host, c HostChange) error {
			i := h.Interfaces[c.Interface]
			a := i.Addresses[c.Address]
			a.IP = c.To
			i.Addresses[c.Address] = a
			h.Interfaces[c.Interface] = i
			return nil
		}},
	"mac": {iface: true,
		source: func(host string, c HostChange) string {
			return inventory.HostSource(host) + ".interfaces." + c.Interface + ".mac"
		},
		read: func(h inventory.Host, c HostChange) (string, bool) {
			i, ok := h.Interfaces[c.Interface]
			return cmp.Or(i.MAC, noMAC), ok
		},
		write: func(h *inventory.Host, c HostChange) error {
			i := h.Interfaces[c.Interface]
			if i.MAC = storedMAC(c.To); i.MAC == noMAC {
				i.MAC = ""
			}
			h.Interfaces[c.Interface] = i
			return nil
		},
		stored: storedMAC},
	"endpoint": {network: true,
		source: func(host string, c HostChange) string {
			return inventory.HostSource(host) + ".endpoints." + c.Network + ".address"
		},
		read: func(h inventory.Host, c HostChange) (string, bool) {
			e, ok := h.Endpoints[c.Network]
			return e.Address, ok && e.From == nil && e.Self == nil
		},
		write: func(h *inventory.Host, c HostChange) error {
			e := h.Endpoints[c.Network]
			e.Address = c.To
			h.Endpoints[c.Network] = e
			return nil
		}},
	"target": {network: true,
		source: func(host string, c HostChange) string {
			return inventory.HostSource(host) + ".endpoints." + c.Network + ".from"
		},
		read: func(h inventory.Host, c HostChange) (string, bool) {
			e, ok := h.Endpoints[c.Network]
			if !ok || e.From == nil {
				return "", false
			}
			return e.From.Interface + "/" + e.From.Address, true
		},
		write: func(h *inventory.Host, c HostChange) error {
			i, a, ok := strings.Cut(c.To, "/")
			if !ok || i == "" || a == "" || strings.Contains(a, "/") {
				return errors.New("endpoint target must be interface/address")
			}
			e := h.Endpoints[c.Network]
			e.From = &inventory.AddressRef{Interface: i, Address: a}
			h.Endpoints[c.Network] = e
			return nil
		}},
}

// noMAC is how a host edit names an interface with no MAC.
const noMAC = "(none)"

func storedMAC(to string) string {
	if to == noMAC {
		return to
	}
	return inventory.NormalizeMAC(to)
}

// check reports a host edit that does not name its field the way its kind
// requires.
func (c HostChange) check() error {
	f, ok := hostFields[c.Kind]
	if !ok {
		return fmt.Errorf("unknown host edit kind %q", c.Kind)
	}
	if (c.Interface != "") != f.iface || (c.Address != "") != f.address || (c.Network != "") != f.network {
		return fmt.Errorf("host edit %s %q: names the wrong fields for its kind", c.Kind, hostChangeTarget(c))
	}
	if c.From == "" || c.To == "" {
		return fmt.Errorf("host edit %s %q: needs from and to", c.Kind, hostChangeTarget(c))
	}
	return nil
}

// storedTo is the value c.To reads back as once written.
func (c HostChange) storedTo() string {
	if f := hostFields[c.Kind]; f.stored != nil {
		return f.stored(c.To)
	}
	return c.To
}

// HostEdits is every authored field of h a host edit can change, each as
// an unchanged HostChange whose From and To are its current value: per
// interface its MAC then its addresses, then each endpoint, in name order.
// An endpoint that names its own host has nothing to edit.
func HostEdits(h inventory.Host) []HostChange {
	var out []HostChange
	try := func(at HostChange) {
		for _, kind := range slices.Sorted(maps.Keys(hostFields)) {
			f := hostFields[kind]
			if f.iface != (at.Interface != "") || f.address != (at.Address != "") || f.network != (at.Network != "") {
				continue
			}
			c := at
			c.Kind = kind
			if value, ok := f.read(h, c); ok {
				c.From, c.To = value, value
				out = append(out, c)
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(h.Interfaces)) {
		try(HostChange{Interface: name})
		for _, address := range slices.Sorted(maps.Keys(h.Interfaces[name].Addresses)) {
			try(HostChange{Interface: name, Address: address})
		}
	}
	for _, network := range slices.Sorted(maps.Keys(h.Endpoints)) {
		try(HostChange{Network: network})
	}
	return out
}

// Source is where c's field is written in host's record.
func (c HostChange) Source(host string) string {
	if f, ok := hostFields[c.Kind]; ok {
		return f.source(host, c)
	}
	return inventory.HostSource(host)
}

// HostValue is shared by planning, retry checks and callers.
func HostValue(h inventory.Host, c HostChange) (string, error) {
	if f, ok := hostFields[c.Kind]; ok {
		if value, ok := f.read(h, c); ok {
			return value, nil
		}
	}
	return "", fmt.Errorf("host edit %s has no matching authored field", c.Kind)
}

func applyHostChanges(inv *inventory.Root, index int, changes []HostChange) error {
	n := inv.Nodes[index]
	if len(changes) == 0 {
		return nil
	}
	if n.Host == "" {
		return errors.New("host edits require a host reference")
	}
	h := inv.Hosts[n.Host]
	for _, c := range changes {
		value, err := HostValue(h, c)
		if err != nil {
			return err
		}
		if value != c.From {
			return fmt.Errorf("stale host edit %s: expected %q, got %q", c.Kind, c.From, value)
		}
		if err := hostFields[c.Kind].write(&h, c); err != nil {
			return err
		}
	}
	inv.Hosts[n.Host] = h
	return nil
}

func migrationNodeNetworks(inv *inventory.Root, n inventory.Node) map[string]bool {
	out := map[string]bool{}
	for name := range n.Networks {
		out[name] = true
	}
	if n.Host != "" {
		h := inv.Hosts[n.Host]
		for _, i := range h.Interfaces {
			for _, a := range i.Addresses {
				out[a.Network] = true
			}
		}
		for _, name := range h.Reaches {
			out[name] = true
		}
	}
	return out
}

// hostChangeTarget names what a host edit changes: interface/address for an
// IP, the interface for a MAC, the network scope for an endpoint.
func hostChangeTarget(c HostChange) string {
	var parts []string
	for _, part := range []string{c.Interface, c.Address, c.Network} {
		if part != "" {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, "/")
}
