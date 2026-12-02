package validate_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
	"github.com/d0u9/rhumb/validate"
)

func TestRule8AllowsDifferentOriginSuccessors(t *testing.T) {
	issues := originIssues(t, func(inv *inventory.Root) {
		inv.Routes["other-monitor"] = inventory.Route{Hops: []string{"host-a/monitor-01", "host-b/web-01:web"}}
	})
	if slices.ContainsFunc(issues, func(issue validate.Issue) bool {
		return strings.Contains(issue.Message, "has different successors")
	}) {
		t.Fatalf("rule 8 reported the origin: %+v", issues)
	}
}

func TestUserCannotOpenOriginRoute(t *testing.T) {
	issues := originIssues(t, func(inv *inventory.Root) {
		user := inv.Users["alice"]
		user.Access = append(user.Access, "push-monitor")
		inv.Users["alice"] = user
	})
	want := `user "alice": route "push-monitor" belongs to origin "host-a/monitor-01" and cannot be granted to users`
	if !slices.Contains(issues, validate.Issue{Message: want}) {
		t.Fatalf("missing origin grant diagnostic: %+v", issues)
	}
}

func TestOriginCannotBeItsOwnFirstHop(t *testing.T) {
	issues := originIssues(t, func(inv *inventory.Root) {
		for i := range inv.Nodes {
			if inv.Nodes[i].ID == "host-a" {
				inv.Nodes[i].Instances[0].Ports = inventory.PortsOf(map[string]int{"web": 8090})
			}
		}
		inv.Routes["push-monitor"] = inventory.Route{Hops: []string{"host-a/monitor-01", "host-a/monitor-01:web"}}
	})
	want := `route "push-monitor" names instance "host-a/monitor-01" twice`
	if !slices.Contains(issues, validate.Issue{Message: want}) {
		t.Fatalf("missing repeated origin diagnostic: %+v", issues)
	}
}

func originIssues(t *testing.T, configure func(*inventory.Root)) []validate.Issue {
	t.Helper()
	l, err := engine.Load("../derive/testdata/route-origin")
	if err != nil {
		t.Fatal(err)
	}
	inv := l.Inv.Clone()
	configure(inv)
	g := resolve.Resolve(inv)
	model, err := derive.Derive(g, l.Manifests)
	if err != nil {
		t.Fatal(err)
	}
	return validate.CheckModelRulesForTest(validate.Input{Graph: g, Manifests: l.Manifests, Exports: l.Exports, Model: model})
}

func TestOriginPrincipalMustHaveDefaultCredential(t *testing.T) {
	issues := originIssues(t, func(inv *inventory.Root) {
		for i := range inv.Nodes {
			if inv.Nodes[i].ID == "host-a" {
				inv.Nodes[i].Instances[0].Principal = "alice"
			}
		}
		user := inv.Users["alice"]
		user.Credentials = map[string]inventory.Credential{"phone": {}}
		inv.Users["alice"] = user
	})
	if !slices.ContainsFunc(issues, func(issue validate.Issue) bool {
		return strings.Contains(issue.Message, `has no "default" credential for origin route`)
	}) {
		t.Fatalf("missing diagnostic: %+v", issues)
	}
}

func TestAccessSetsRejectNestedSet(t *testing.T) {
	issues := originIssues(t, func(inv *inventory.Root) {
		inv.Sets = map[string][]string{"inner": {}, "outer": {"@inner"}}
	})
	if !slices.ContainsFunc(issues, func(i validate.Issue) bool { return strings.Contains(i.Message, `set "outer" names route "@inner"`) }) {
		t.Fatalf("missing nested set diagnostic: %v", issues)
	}
}
