package derive

import (
	"fmt"
	"maps"
	"net/netip"
	"slices"

	"github.com/d0u9/rhumb/inventory"
)

// MaxCNAMEHops bounds each resolution, including service and device aliases.
const MaxCNAMEHops = 8

func addressName(name, address, source string) (Name, bool) {
	ip, err := netip.ParseAddr(address)
	if err != nil || ip.Zone() != "" {
		return Name{}, false
	}
	kind := "A"
	if !ip.Unmap().Is4() {
		kind = "AAAA"
	}
	return Name{Name: name, Type: kind, Value: ip.Unmap().String(), Source: source}, true
}

func (t *nameTables) addAliases(input map[string]string) {
	aliases := map[string]string{}
	sources := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(input)) {
		target := inventory.CanonicalName(input[name])
		key := inventory.CanonicalName(name)
		source := inventory.NamesFilename + ": names." + name
		if !inventory.ValidDNSName(key) || !inventory.ValidDNSName(target) {
			t.conflicts = append(t.conflicts, source+": alias and target must be DNS names")
			continue
		}
		if prior, ok := sources[key]; ok {
			t.conflicts = append(t.conflicts, source+": duplicate DNS name also defined at "+prior)
			continue
		}
		aliases[key], sources[key] = target, source
	}
	added := map[string]bool{}
	found := map[string]bool{}
	keys := slices.Sorted(maps.Keys(aliases))
	// Each pass makes aliases whose targets are now present visible to the next pass.
	for range len(aliases) {
		changed := false
		for _, network := range slices.Sorted(maps.Keys(t.byKey)) {
			for _, name := range keys {
				key := network + "\x00" + name
				if added[key] {
					continue
				}
				targetExists := holds(t.byKey[network], aliases[name])
				collides := holds(t.byKey[network], name)
				if !targetExists && !collides {
					continue
				}
				t.add(network, Name{Name: name, Type: "CNAME", Value: aliases[name], Source: sources[name]})
				added[key], found[name], changed = true, true, true
			}
		}
		if !changed {
			break
		}
	}
	for _, name := range keys {
		if found[name] {
			continue
		}
		seen := map[string]bool{}
		at := name
		for aliases[at] != "" && !seen[at] {
			seen[at] = true
			at = aliases[at]
		}
		if seen[at] {
			t.conflicts = append(t.conflicts, sources[name]+": CNAME cycle")
		} else {
			t.conflicts = append(t.conflicts, sources[name]+": target "+aliases[name]+" is absent from every network")
		}
	}
}

// FlattenNames resolves within one table without DNS lookups. Invalid input
// returns no records, so a hosts-only backend cannot publish a partial table.
func FlattenNames(records []Name) ([]Name, []string) { return resolveNames(records, true) }

func resolveNames(records []Name, flatten bool) ([]Name, []string) {
	table := map[recordKey]Name{}
	var issues []string
	for _, n := range records {
		n.Name = inventory.CanonicalName(n.Name)
		if !inventory.ValidDNSName(n.Name) {
			issues = append(issues, fmt.Sprintf("%s: invalid DNS name %q", n.Source, n.Name))
		}
		if n.Type == "CNAME" && !inventory.ValidDNSName(n.Value) {
			issues = append(issues, fmt.Sprintf("%s: invalid CNAME target %q", n.Source, n.Value))
		}
		if prev, exists := clash(table, n); exists {
			issues = append(issues, fmt.Sprintf("duplicate DNS name %q (%s and %s)", n.Name, prev.Source, n.Source))
		}
		table[keyOf(n.Name, n.Type)] = n
	}
	var out []Name
	for _, key := range slices.SortedFunc(maps.Keys(table), recordKey.compare) {
		record := table[key]
		ends, ok := followCNAMEs(table, record, flatten, &issues)
		if !ok {
			continue
		}
		for _, at := range ends {
			ip, err := netip.ParseAddr(at.Value)
			if err != nil || ip.Zone() != "" || (at.Type != "A" && at.Type != "AAAA") || (at.Type == "A") != ip.Is4() {
				issues = append(issues, fmt.Sprintf("%s: invalid %s record %q", at.Source, at.Type, at.Name))
				continue
			}
			resolved := record
			resolved.Type, resolved.Value, resolved.External = at.Type, at.Value, false
			out = append(out, resolved)
		}
	}
	if len(issues) > 0 {
		slices.Sort(issues)
		return nil, issues
	}
	return out, nil
}

// followCNAMEs is the address records record resolves to in table: itself,
// or what its CNAME chain ends at — an A, an AAAA, or both. Not ok when
// the chain is broken, cyclic, too long, or leaves the table.
func followCNAMEs(table map[recordKey]Name, record Name, flatten bool, issues *[]string) ([]Name, bool) {
	at := record
	seen := map[string]bool{}
	for hops := 0; at.Type == "CNAME"; hops++ {
		if seen[at.Name] {
			*issues = append(*issues, fmt.Sprintf("%s: CNAME cycle resolving %q", record.Source, record.Name))
			return nil, false
		}
		seen[at.Name] = true
		if hops == MaxCNAMEHops {
			*issues = append(*issues, fmt.Sprintf("%s: %q exceeds %d CNAME hops", record.Source, record.Name, MaxCNAMEHops))
			return nil, false
		}
		target := inventory.CanonicalName(at.Value)
		next, ok := table[recordKey{target, false}]
		if !ok {
			next, ok = table[recordKey{target, true}]
		}
		if !ok {
			if !at.External {
				*issues = append(*issues, fmt.Sprintf("%s: CNAME %q target %q is absent from this network", at.Source, at.Name, target))
			} else if flatten {
				*issues = append(*issues, fmt.Sprintf("%s: cannot flatten external CNAME target %q without a DNS lookup", at.Source, target))
			}
			return nil, false
		}
		at = next
	}
	ends := []Name{at}
	if at.Name != record.Name && at.Type == "A" {
		if aaaa, ok := table[recordKey{at.Name, true}]; ok {
			ends = append(ends, aaaa)
		}
	}
	return ends, true
}
