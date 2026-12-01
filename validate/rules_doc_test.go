package validate

import (
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The filesystem check for missing and orphaned secrets runs in cli/check.go.
var outsideValidate = []int{15}

// derive.Derive reports these while building a route, export or link.
var derivedRules = []int{10, 11, 38, 41}

func TestRulesMatchValidationDocumentation(t *testing.T) {
	data, err := os.ReadFile("../docs/inventory.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, found := strings.Cut(string(data), "\n## Validation\n")
	if !found {
		t.Fatal("missing Validation section")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	number := regexp.MustCompile(`(?m)^([0-9]+)\. \S`)
	var documented []int
	for _, match := range number.FindAllStringSubmatch(section, -1) {
		id, err := strconv.Atoi(match[1])
		if err != nil {
			t.Fatal(err)
		}
		documented = append(documented, id)
	}

	seen := map[int]bool{}
	registered := slices.Concat(outsideValidate, derivedRules)
	for _, id := range registered {
		seen[id] = true
	}
	for _, rule := range rules {
		if len(rule.IDs) == 0 || strings.TrimSpace(rule.Name) == "" || rule.Check == nil {
			t.Errorf("rule %v needs IDs, a name and a check", rule.IDs)
		}
		for _, id := range rule.IDs {
			if seen[id] {
				t.Errorf("duplicate validation rule %d", id)
			}
			seen[id] = true
			registered = append(registered, id)
		}
	}
	slices.Sort(documented)
	slices.Sort(registered)
	if !slices.Equal(documented, registered) {
		t.Errorf("documented rule IDs %v, registered and external IDs %v", documented, registered)
	}
}

// DocumentedRuleIDsForTest exposes the registry and the checks owned by derive and the CLI
// to the external golden coverage test.
func DocumentedRuleIDsForTest() []int {
	ids := slices.Concat(outsideValidate, derivedRules)
	for _, rule := range rules {
		ids = append(ids, rule.IDs...)
	}
	return ids
}
