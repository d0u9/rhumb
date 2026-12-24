package validate

import (
	"reflect"
	"testing"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/internal/limits"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

func TestRuleLimits(t *testing.T) {
	finite := &limits.Limits{Memory: &limits.Limit{Max: 1 << 30, Written: "1g"}}
	unlimited := &limits.Limits{Memory: &limits.Limit{Written: limits.Unlimited}}
	manifests := map[string]confgen.Manifest{
		"generated": {Limits: finite}, "own": {Limits: finite}, "rendered": {Limits: finite},
	}
	deployments := containers(map[string]confgen.Container{"generated": {}, "own": {Compose: "compose.yaml"}})
	for _, tc := range []struct {
		name  string
		inst  inventory.Instance
		procs map[string]inventory.ProcessDecl
		want  []string
	}{
		{"generated compose", inventory.Instance{Service: "generated", Runtime: "docker"}, nil, nil},
		{"host", inventory.Instance{Service: "own"}, nil, nil},
		{"own compose", inventory.Instance{Service: "own", Runtime: "docker"}, nil,
			[]string{`instance "host-a/example": limits memory: service "own" writes its own compose file, which has to set them itself`}},
		{"no container section", inventory.Instance{Service: "rendered", Runtime: "docker"}, nil,
			[]string{`instance "host-a/example": limits memory: service "rendered" has no container section in deploy.yaml to start it from, so nothing would enforce them`}},
		{"opted out", inventory.Instance{Service: "own", Runtime: "docker", Limits: unlimited}, nil, nil},
		{"member", inventory.Instance{Service: "generated", Process: "program", Limits: finite},
			map[string]inventory.ProcessDecl{"program": {Service: "generated"}},
			[]string{`instance "host-a/example": limits are of a whole program: write them on process "program", which runs it`}},
		{"process", inventory.Instance{Service: "generated", Runtime: "docker", Process: "program"},
			map[string]inventory.ProcessDecl{"program": {Service: "own"}},
			[]string{`instance "host-a/program": limits memory: service "own" writes its own compose file, which has to set them itself`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.inst.ID, tc.inst.Name = "host-a/example", "example"
			inv := &inventory.Root{Nodes: []inventory.Node{{ID: "host-a", Instances: []inventory.Instance{tc.inst}, ProcessDecls: tc.procs}}}
			g := resolve.Resolve(inv)
			c := newCheckContext(g, manifests, nil, derive.Empty(g, manifests), nil)
			c.deployments = deployments
			ruleLimits(c)
			if got := messages(c.issues); !reflect.DeepEqual(got, tc.want) && len(got)+len(tc.want) > 0 {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
