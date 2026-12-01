package validate_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const rulesToCover = 32

// Representative diagnostics for rules 1–32 in docs/inventory.md. The
// command currently prints message text without rule numbers.
var ruleMessage = [rulesToCover + 1]string{
	1:  `^networks\.yaml: universal .* does not name a network in the list`,
	2:  `^instance .*: service .* is not defined`,
	3:  `^(user|node) "[^"]+": export .* is not one of the ways .* is written out`,
	4:  `^route .*: hop .*: instance .* has no port`,
	5:  `^instance .*: port "self" is reserved`,
	6:  `^node .*: owner .* is not a user`,
	7:  `^node .*: (instance .* overrides nothing this node derives|override .* sets .*; an override may only set)`,
	8:  `^instance .* has different successors in routes .*rule-based routing is not supported`,
	9:  `^route .* names instance .* twice`,
	10: `^derive: route "[^"]+": .* share no reachable network`,
	// The managed-device export adds "for <device>" to the route error.
	// The documented loopback-only bind check has no diagnostic of its own.
	11: `^derive: route "[^"]+" for host-[a-z0-9-]+: .* share no reachable network`,
	12: `^user .*: credential .* reaches unknown network`,
	13: `account .* is rendered by more than one principal`,
	14: `bind the same address, port and protocol`,
	15: `^secret (missing|orphaned):|path(s)? missing and .* orphaned: this may be a rename`,
	16: `\.previous: [0-9]+ days old, over the seven-day limit`,
	17: `in route .* which declares no published name`,
	18: `^published name .* is declared by`,
	19: `needs the shared secrets of .* which hands out none`,
	20: `profiles belong to a device, and this node has no owner`,
	21: `^route .* ends on .* which forwards`,
	22: `dispatches by port, and its port .* has different successors`,
	23: `^instance .*: runtime .* is not "host", "docker" or "podman"`,
	24: `deploy dir .* is not an absolute path|writes deploy values, and service .* holds neither`,
	25: `a port mapping is derived from ports and from the edges into it`,
	26: `^instance .*: principal .* (is not a user|is unused because service)`,
	27: `^network .*: subnet .* is not a CIDR prefix`,
	28: `^on network .* address .* is held by .* and`,
	29: `^nodes/.*: host .* does not exist`,
	30: `^names\.yaml: .*: target .* is absent from every network`,
	31: `^instance .* dials .* at instance .* which does not exist`,
	32: `^node .*: container network .* is listed twice`,
}

func checkRuleCoverage(t *testing.T, dir string, reports []string) {
	t.Helper()
	var matchers [rulesToCover + 1]*regexp.Regexp
	for id := 1; id <= rulesToCover; id++ {
		if ruleMessage[id] == "" {
			t.Fatalf("validation rule %d has no diagnostic pattern", id)
		}
		matchers[id] = regexp.MustCompile(ruleMessage[id])
	}
	var counts [rulesToCover + 1]int
	for _, report := range reports {
		data, err := os.ReadFile(filepath.Join(dir, report))
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.SplitSeq(string(data), "\n") {
			matched := 0
			for id := 1; id <= rulesToCover; id++ {
				if matchers[id].MatchString(line) {
					if matched != 0 {
						t.Errorf("%s: rules %d and %d both match %q", report, matched, id, line)
					}
					matched = id
					counts[id]++
				}
			}
			// Every diagnostic in a negative root belongs to a rule: one no
			// pattern claims is a new or reworded message to map above.
			if line != "" && matched == 0 {
				t.Errorf("%s: no rule pattern matches %q", report, line)
			}
		}
	}
	for id := 1; id <= rulesToCover; id++ {
		if counts[id] == 0 {
			t.Errorf("validation rule %d appears in no negative golden", id)
		} else {
			t.Logf("validation rule %02d: %d diagnostic(s)", id, counts[id])
		}
	}
}
