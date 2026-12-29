package validate_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
	"github.com/d0u9/rhumb/validate"
)

const rulesToCover = 53

// Representative diagnostics for the numbered rules in docs/inventory.md. The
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
	23: `^instance .*: runtime .* is not one of`,
	24: `deploy dir .* is not an absolute path|writes deploy values, and service .* has no container section`,
	25: `a port mapping is derived from ports and from the edges into it`,
	26: `^instance .*: principal .* (is not a user|is unused because service)`,
	27: `^network .*: subnet .* is not a CIDR prefix`,
	28: `^on network .* address .* is held by .* and`,
	29: `^nodes/.*: host .* does not exist`,
	30: `^names\.yaml: .*: target .* is absent from every network`,
	31: `^instance .* dials .* at instance .* which does not exist`,
	32: `^node .*: container network .* is listed twice`,
	33: `^route .* is scoped to .* and its entry .* has no address there`,
	34: `^set .* names route .* which does not exist`,
	35: `^instance .* dials .* by service:`,
	36: `^node .*: account .* has no uid`,
	37: `^link .*: (from|to) .* does not declare link\.(from|to)`,
	38: `^derive: link .* share no reachable network`,
	39: `is a link's to port; a port is a route's or a link's, never both`,
	40: `ends links .* whose other end runs on .* an edge from it there would ride one chosen by nothing`,
	41: `^derive: route .* is a container and .* is on its node's network: .* writes a gateway`,
	42: `^process .*: service .* renders nothing`,
	43: `^process .*: no instance names it`,
	44: `^node .*: (platform|service_manager) `,
	45: `^instance .*: unknown .*; a container's deploy takes`,
	46: `^service .*: no role declared$`,
	47: `^(naming\.yaml: |hosts\.yaml: .*(naming\.|\.primary: |: alias |: has the key of |: zone and primary ))`,
	48: `^node .*: uplink of network .* is not a network device name`,
	49: `^instance .*: limits (are of a whole program|[a-z, ]+: service )`,
	50: `^node .*: (instance|profile) .* and (instance|profile) .* are both installed in `,
	51: `^instance .*, with deploy.yaml of service .*: `,
	52: `needs the certificate of .* which holds `,
	53: `^[^ ]+/self/[^ ]+: (made for|not a certificate) `,
}

func checkRuleCoverage(t *testing.T, dir string, reports []string) {
	t.Helper()
	ids := validate.DocumentedRuleIDsForTest()
	slices.Sort(ids)
	if len(ids) != rulesToCover || ids[len(ids)-1] != rulesToCover {
		t.Fatalf("update rule patterns for the current registry: %v", ids)
	}
	var matchers [rulesToCover + 1]*regexp.Regexp
	for id := 1; id <= rulesToCover; id++ {
		if ruleMessage[id] == "" {
			t.Fatalf("validation rule %d has no diagnostic pattern", id)
		}
		matchers[id] = regexp.MustCompile(ruleMessage[id])
	}
	var counts [rulesToCover + 1]int
	check := func(name, line string, strict bool) {
		matched := 0
		for id := 1; id <= rulesToCover; id++ {
			if !matchers[id].MatchString(line) {
				continue
			}
			if matched != 0 {
				t.Errorf("%s: rules %d and %d both match %q", name, matched, id, line)
			}
			matched = id
			counts[id]++
		}
		if strict && line != "" && matched == 0 {
			t.Errorf("%s: no rule pattern matches %q", name, line)
		}
	}
	read := func(path string, strict bool) {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.SplitSeq(string(data), "\n") {
			check(path, line, strict)
		}
	}
	for _, report := range reports {
		read(filepath.Join(dir, report), true)
	}
	supplemental, err := filepath.Glob("testdata/diagnostics/*.golden")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range supplemental {
		read(path, false)
	}
	read(filepath.Join(dir, "reverse-exit-no-shared-network", "load-error.golden"), false)
	for _, issue := range ruleLinkExamples(t) {
		check("link rule example", issue, false)
	}
	for _, name := range []string{"wrong-deploy-key.golden", "no-role.golden", "certificate-unreadable.golden"} {
		read(filepath.Join("..", "cli", "testdata", "check", name), false)
	}
	for id := 1; id <= rulesToCover; id++ {
		if counts[id] == 0 {
			t.Errorf("validation rule %d appears in no test data", id)
		} else {
			t.Logf("validation rule %02d: %d diagnostic(s)", id, counts[id])
		}
	}
}

func ruleLinkExamples(t *testing.T) []string {
	t.Helper()
	root := t.TempDir()
	data, err := os.ReadFile("testdata/rule-coverage/links.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, inventory.LinksFilename), data, 0o600); err != nil {
		t.Fatal(err)
	}
	inv, err := inventory.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	inv.Nodes = []inventory.Node{
		{ID: "host-a", Instances: []inventory.Instance{{ID: "host-a/example-client", Service: "example-client"}}},
		{ID: "host-b", Instances: []inventory.Instance{{ID: "host-b/example-server", Service: "example-server", Ports: inventory.PortsOf(map[string]int{"web": 80})}}},
	}
	inv.Routes = map[string]inventory.Route{"example": {Hops: []string{"host-b/example-server:web"}}}
	manifests := map[string]confgen.Manifest{"example-client": {}, "example-server": {}}
	g := resolve.Resolve(inv)
	model := derive.Empty(g, manifests)
	issues := validate.CheckModelRulesForTest(validate.Input{Graph: g, Manifests: manifests, Model: model})
	out := make([]string, 0, len(issues)+1)
	for _, issue := range issues {
		out = append(out, issue.Message)
	}

	// Rule 38 is reported before Validate can run. One link is enough.
	link := inv.Links["example-one"]
	inv.Links = map[string]inventory.Link{"example-one": link}
	if _, err := derive.Derive(resolve.Resolve(inv), manifests); err != nil {
		out = append(out, err.Error())
	}
	return out
}
