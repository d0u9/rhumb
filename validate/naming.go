package validate

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/inventory"
)

// ruleNaming checks naming.yaml and every host and device whose names it
// builds: each part a DNS label, each zone and interface key declared, and
// each identifier on its pattern.
func ruleNaming(c *checkContext) {
	start := len(c.issues)
	add := func(source, message string, args ...any) {
		c.add("%s: %s", source, fmt.Sprintf(message, args...))
	}
	checkNaming(add, c.inv)
	keys := map[string]string{}
	for _, a := range c.inv.Attached() {
		if prior, ok := keys[a.Key]; ok {
			add(a.Source, "has the key of %s", prior)
		}
		keys[a.Key] = a.Source
		checkNamed(add, c.inv.Naming, a)
	}
	checkNamePatterns(add, c.inv)
	sortIssues(c.issues[start:])
}

// checkNaming checks that each declared part of a name is a DNS label, the
// devices' zone is declared, and a domain exists once anything is named.
func checkNaming(add func(string, string, ...any), inv *inventory.Root) {
	naming, source := inv.Naming, inventory.NamingFilename
	if naming.Domain != "" && !inventory.ValidDNSName(naming.Domain) {
		add(source, "domain %q is not a DNS name", naming.Domain)
	}
	for _, zone := range slices.Sorted(maps.Keys(naming.Zones)) {
		if domain := naming.Zones[zone].Domain; domain != nil && !inventory.ValidDNSName(*domain) {
			add(source, "zones.%s.domain %q is not a DNS name", zone, *domain)
		}
	}
	for _, label := range slices.Concat(slices.Sorted(maps.Keys(naming.Zones)), naming.Interfaces) {
		if !dnsLabel(label) {
			add(source, "%q is not a DNS label", label)
		}
	}
	if _, ok := naming.Zones[naming.DeviceZone]; naming.DeviceZone != "" && !ok {
		add(source, "device_zone %q is not one of zones", naming.DeviceZone)
	}
	if naming.ContainerZone != "" {
		if _, ok := naming.Zones[naming.ContainerZone]; !ok {
			add(source, "container_zone %q is not one of zones", naming.ContainerZone)
		} else {
			checkContainerNames(add, inv)
		}
	}
}

// checkContainerNames checks that each container on a network has a DNS
// name in the container zone.
func checkContainerNames(add func(string, string, ...any), inv *inventory.Root) {
	for _, m := range inv.ContainerMembers() {
		if alias := inventory.LocalName(m.Owner); !dnsLabel(alias) {
			add(m.Owner, "%q is not a DNS label", alias)
		} else if _, err := inv.Naming.Name(alias, inv.Naming.ContainerZone); err != nil {
			add(m.Owner, "%s", err)
		}
	}
}

// checkNamed checks one host or device: without an alias it names
// nothing; with one, alias, zone, primary and interface keys hold.
func checkNamed(add func(string, string, ...any), naming inventory.Naming, a inventory.Attached) {
	if a.Alias == "" {
		if a.Zone != "" || a.Primary != "" {
			add(a.Source, "zone and primary name a host only with an alias")
		}
		return
	}
	if !dnsLabel(a.Alias) {
		add(a.Source, "alias %q is not a DNS label", a.Alias)
	}
	if a.Zone == "" {
		add(a.Source, "zone %q is not one of naming.zones", a.Zone)
	} else if _, err := naming.Name(a.Alias, a.Zone); err != nil {
		add(a.Source, "%s", err)
	}
	if _, ok := a.Interfaces[a.Primary]; !ok && len(a.Interfaces) > 0 {
		add(a.Source+".primary", "names no interface of its own: %q", a.Primary)
	}
	for name := range a.Interfaces {
		if !slices.Contains(naming.Interfaces, name) {
			add(inventory.InterfaceSource(a.Source, name), "is not one of naming.interfaces")
		}
	}
}

// checkNamePatterns checks each identifier against the pattern naming
// declares for its kind, and a node's directory against the group its ID
// names.
func checkNamePatterns(add func(string, string, ...any), inv *inventory.Root) {
	source := inventory.NamingFilename + ": match."
	match := inv.Naming.Match
	if re := namePattern(add, source+"nodes", match.Nodes); re != nil {
		for _, n := range inv.Nodes {
			group, matched, grouped := inventory.MatchNodeGroup(re, n.ID)
			switch {
			case !matched:
				add(source+"nodes", "node %q does not match %q", n.ID, match.Nodes)
			case grouped && group != n.Group:
				add(source+"nodes", "node %q is in directory %q, and its ID names group %q", n.ID, n.Group, group)
			}
		}
	}
	checkKeys(add, source+"hosts", match.Hosts, slices.Sorted(maps.Keys(inv.Hosts)))
	checkKeys(add, source+"devices", match.Devices, slices.Sorted(maps.Keys(inv.Devices)))
}

// checkKeys reports each key pattern does not match.
func checkKeys(add func(string, string, ...any), source, pattern string, keys []string) {
	if re := namePattern(add, source, pattern); re != nil {
		for _, key := range keys {
			if !re.MatchString(key) {
				add(source, "%q does not match %q", key, pattern)
			}
		}
	}
}

// namePattern compiles pattern anchored at both ends; nil when it is empty
// or does not compile, which it reports.
func namePattern(add func(string, string, ...any), source, pattern string) *regexp.Regexp {
	if pattern == "" {
		return nil
	}
	re, err := inventory.CompileNamePattern(pattern)
	if err != nil {
		add(source, "%s", err)
		return nil
	}
	return re
}

func dnsLabel(s string) bool { return !strings.Contains(s, ".") && inventory.ValidDNSName(s) }
