package inventory

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Attachment is what a host and a device both have: interfaces, and the
// one that answers for their own name.
type Attachment struct {
	// Primary is the interface that answers for the owner's own name.
	Primary    string               `yaml:"primary,omitempty"`
	Interfaces map[string]Interface `yaml:"interfaces,omitempty"`
}

// Device is an appliance nothing is deployed to: a switch, a printer, a
// board. Its key in hosts.yaml is its alias, and its zone is
// Naming.DeviceZone.
type Device struct {
	Attachment `yaml:",inline"`
}

// Naming is naming.yaml: how DNS names are built and the patterns
// identifiers follow. The user's rules, not rhumb's.
type Naming struct {
	Domain string `yaml:"domain"`
	// Zones are the zones a host may name, one per kind of machine;
	// DeviceZone is among them.
	Zones map[string]Zone `yaml:"zones,omitempty"`
	// DeviceZone is the zone every device is in.
	DeviceZone string `yaml:"device_zone,omitempty"`
	// ContainerZone is the zone of every container that is a member of a
	// network; empty publishes no name for one.
	ContainerZone string `yaml:"container_zone,omitempty"`
	// Interfaces are the interface keys a named host or device may use.
	Interfaces []string `yaml:"interfaces,omitempty"`
	// Match is the patterns identifiers must follow.
	Match NamePatterns `yaml:"match,omitempty"`
}

// Zone optionally overrides the default DNS domain.
type Zone struct {
	Domain *string `yaml:"domain,omitempty"`
}

// Name builds the DNS name for an alias in a declared zone.
func (n Naming) Name(alias, zone string) (string, error) {
	if alias == "" || zone == "" {
		return "", fmt.Errorf("needs an alias and zone")
	}
	z, ok := n.Zones[zone]
	if !ok {
		return "", fmt.Errorf("zone %q is not one of naming.zones", zone)
	}
	domain := n.Domain
	if z.Domain != nil {
		domain = *z.Domain
	}
	if domain == "" {
		return "", fmt.Errorf("zone %q declares no domain", zone)
	}
	name := alias + "." + zone + "." + domain
	if !ValidDNSName(domain) || !ValidDNSName(name) {
		return "", fmt.Errorf("%q is not a DNS name", name)
	}
	return name, nil
}

// ContainerName is the DNS name of the container that owner, an instance or
// process ID, runs in, as a member of a network; empty when ContainerZone is
// unset or the parts build no DNS name.
func (n Naming) ContainerName(owner string) string {
	if n.ContainerZone == "" {
		return ""
	}
	name, _ := n.Name(LocalName(owner), n.ContainerZone)
	return name
}

// InDomain reports whether name belongs to domain, excluding more specific
// DNS domains declared in the naming configuration.
func (n Naming) InDomain(name, domain string) bool {
	name, domain = CanonicalName(name), CanonicalName(domain)
	within := func(suffix string) bool {
		return name == suffix || strings.HasSuffix(name, "."+suffix)
	}
	moreSpecific := func(candidate string) bool {
		candidate = CanonicalName(candidate)
		return strings.HasSuffix(candidate, "."+domain) && within(candidate)
	}
	if !within(domain) || moreSpecific(n.Domain) {
		return false
	}
	for _, zone := range n.Zones {
		if zone.Domain != nil && moreSpecific(*zone.Domain) {
			return false
		}
	}
	return true
}

// NamePatterns are regular expressions node IDs, host keys and device keys
// must match, each whole; empty matches anything. A named group "group" in
// Nodes is the directory under nodes/ the node's file must sit in.
type NamePatterns struct {
	Nodes   string `yaml:"nodes,omitempty"`
	Hosts   string `yaml:"hosts,omitempty"`
	Devices string `yaml:"devices,omitempty"`
}

// CompileNamePattern compiles the inventory's whole-identifier pattern.
// A nil expression means any identifier matches.
func CompileNamePattern(pattern string) (*regexp.Regexp, error) {
	if pattern == "" {
		return nil, nil
	}
	return regexp.Compile("^(?:" + pattern + ")$")
}

// MatchNodeGroup reports whether the node ID matches and whether the naming
// pattern assigns its inventory directory.
func MatchNodeGroup(pattern *regexp.Regexp, id string) (group string, matched, grouped bool) {
	if pattern == nil {
		return "", true, false
	}
	parts := pattern.FindStringSubmatch(id)
	if parts == nil {
		return "", false, false
	}
	if i := pattern.SubexpIndex("group"); i >= 0 {
		return parts[i], true, true
	}
	return "", true, false
}

// Attached is one host or device as everything that reads interfaces sees
// it: its key, where it is written, the alias and zone its names are built
// from, and its attachment. Hosts and devices stay in their own
// collections; this is the one view over both.
type Attached struct {
	Key, Source string
	// Path is where the record sits in hosts.yaml, as YAMLKey spells it.
	Path        []string
	Alias, Zone string
	Attachment
}

// Attached lists every host and then every device, each in key order.
func (r *Root) Attached() []Attached {
	var out []Attached
	for _, key := range slices.Sorted(maps.Keys(r.Hosts)) {
		h := r.Hosts[key]
		out = append(out, Attached{Key: key, Source: HostSource(key), Path: []string{YAMLKey("hostsFile.Hosts"), key},
			Alias: h.Alias, Zone: h.Zone, Attachment: h.Attachment})
	}
	for _, key := range slices.Sorted(maps.Keys(r.Devices)) {
		out = append(out, Attached{Key: key, Source: DeviceSource(key), Path: []string{YAMLKey("hostsFile.Devices"), key},
			Alias: key, Zone: r.Naming.DeviceZone, Attachment: r.Devices[key].Attachment})
	}
	return out
}

// AttachedByKey is the host or device with key.
func (r *Root) AttachedByKey(key string) (Attached, bool) {
	all := r.Attached()
	i := slices.IndexFunc(all, func(a Attached) bool { return a.Key == key })
	if i < 0 {
		return Attached{}, false
	}
	return all[i], true
}

func loadNaming(root string) (Naming, string, error) {
	path := filepath.Join(root, NamingFilename)
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return Naming{}, "", nil
	}
	if err != nil {
		return Naming{}, "", fmt.Errorf("inventory: reading %s: %w", path, err)
	}
	var n Naming
	if err := decodeStrict(data, &n); err != nil {
		return Naming{}, err.Error(), nil
	}
	return n, "", nil
}
