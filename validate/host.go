package validate

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"

	"github.com/d0u9/rhumb/inventory"
)

// checkHosts checks authored host facts without refreshing node values.
func checkHosts(c *checkContext) {
	start := len(c.issues)
	for _, p := range c.g.HostProblems() {
		c.add("%s", p.Message)
	}
	add := func(source, message string, args ...any) {
		c.add("%s: %s", source, fmt.Sprintf(message, args...))
	}
	networks := map[string]bool{}
	for _, n := range c.inv.Networks {
		networks[n] = true
	}
	bound := map[string]string{}
	for _, n := range c.inv.Nodes {
		if n.Broken != "" || n.Host == "" {
			continue
		}

		if prior, ok := bound[n.Host]; ok {
			add(inventory.HostSource(n.Host), "bound by nodes %q and %q", prior, n.ID)
		}
		bound[n.Host] = n.ID
	}
	reserved := map[string]map[string]bool{}
	for id, h := range c.inv.Hosts {
		checkHost(add, id, h, networks, c.inv.Naming)
	}
	for _, a := range c.inv.Attached() {
		checkInterfaces(add, a.Source, a.Interfaces, networks, reserved)
	}
	for key, ips := range reserved {
		if len(ips) > 1 {
			network, mac, _ := strings.Cut(key, "\x00")
			add(inventory.HostsFilename, "MAC %q reserves multiple IPv4 addresses on network %q", mac, network)
		}
	}
	sortIssues(c.issues[start:])
}

func checkHost(add func(string, string, ...any), id string, h inventory.Host, networks map[string]bool, naming inventory.Naming) {
	source := inventory.HostSource(id)
	if !hostLocalID(id) {
		add(source, "invalid host identifier %q", id)
	}
	for _, n := range h.Reaches {
		if !networks[n] {
			add(source+".reaches", "unknown network %q", n)
		}
	}
	for network := range h.Endpoints {
		if !networks[network] {
			add(source+".endpoints", "unknown network %q", network)
		}
		if _, err := h.EndpointAddress(network, naming); err != nil {
			add(source+".endpoints", "%s", err)
		}
	}
}

// checkInterfaces checks the interfaces of the host or device at source.
func checkInterfaces(add func(string, string, ...any), source string, interfaces map[string]inventory.Interface, networks map[string]bool, reserved map[string]map[string]bool) {
	for name, iface := range interfaces {
		loc := inventory.InterfaceSource(source, name)
		if !hostLocalID(name) {
			add(loc, "invalid interface identifier %q", name)
		}
		mac := inventory.NormalizeMAC(iface.MAC)
		if mac != "" && !validMAC(mac) {
			add(loc+".mac", "invalid MAC %q", iface.MAC)
		}
		for aid, address := range iface.Addresses {
			at := loc + ".addresses." + aid
			if !hostLocalID(aid) {
				add(at, "invalid address identifier %q", aid)
			}
			if !networks[address.Network] {
				add(at, "unknown network %q", address.Network)
			}
			ip, err := netip.ParseAddr(address.IP)
			if err != nil || ip.Zone() != "" {
				add(at+".ip", "expected an unscoped IP literal")
			}
			if !address.DHCPReservation {
				continue
			}
			if mac == "" || !validMAC(mac) || err != nil || !ip.Is4() || ip.Zone() != "" {
				add(at+".dhcp_reservation", "requires a valid MAC and IPv4 address")
				continue
			}
			key := address.Network + "\x00" + mac
			if reserved[key] == nil {
				reserved[key] = map[string]bool{}
			}
			reserved[key][ip.String()] = true
		}
	}
}

func hostLocalID(s string) bool {
	if s == "" || strings.TrimSpace(s) != s {
		return false
	}
	for i, c := range s {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
			continue
		}
		if i > 0 && (c == '-' || c == '_') {
			continue
		}
		return false
	}
	return true
}

func validMAC(mac string) bool {
	parts := strings.Split(mac, ":")
	if len(parts) != 6 {
		return false
	}
	for _, p := range parts {
		if _, err := strconv.ParseUint(p, 16, 8); err != nil || len(p) != 2 {
			return false
		}
	}
	return true
}
