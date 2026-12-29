package validate

import (
	"flag"
	"slices"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/internal/golden"
	"github.com/d0u9/rhumb/internal/limits"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

var updateDiagnostics = flag.Bool("update-diagnostics", false, "write the diagnostic baselines")

func TestDiagnosticBaselines(t *testing.T) {
	cases := map[string]func() (*inventory.Root, map[string]confgen.Manifest, map[string]confgen.Export){
		"identifiers":     identifierDiagnostics,
		"profiles":        profileDiagnostics,
		"containers":      containerDiagnostics,
		"routes":          routeDiagnostics,
		"processes-links": processLinkDiagnostics,
		"networks":        networkDiagnostics,
		"derived":         derivedDiagnostics,
		"upstreams":       upstreamDiagnostics,
	}
	expected := map[string][]byte{}
	for name, fixture := range cases {
		inv, manifests, exports := fixture()
		g := resolve.Resolve(inv)
		model, err := derive.Derive(g, manifests)
		if err != nil {
			model = derive.Empty(g, manifests)
		}
		in := Input{Graph: g, Manifests: manifests, Exports: exports, Model: model}
		issues := CheckModelRulesForTest(in)
		// Rules read only what they compute, so reversing them finds the same.
		forward, reversed := issueMessages(issues), issueMessages(CheckModelRulesReversedForTest(in))
		slices.Sort(forward)
		slices.Sort(reversed)
		if !slices.Equal(forward, reversed) {
			t.Errorf("%s: rules in reverse found %v, want %v", name, reversed, forward)
		}
		var report strings.Builder
		for _, issue := range issues {
			report.WriteString(issue.Message + "\n")
		}
		expected[name+".golden"] = []byte(report.String())
	}
	golden.CheckDir(t, "testdata/diagnostics", expected, *updateDiagnostics)
}

func identifierDiagnostics() (*inventory.Root, map[string]confgen.Manifest, map[string]confgen.Export) {
	inv := &inventory.Root{Nodes: []inventory.Node{
		{ID: "host-a", Path: "nodes/example-other.yaml", Platform: "example", Download: "example",
			Accounts:  map[string]inventory.Account{"example-user": {}},
			Instances: []inventory.Instance{{ID: "host-a/example", Name: "example:bad", Service: "example-server"}}},
		{ID: "host-a", Path: "nodes/example-other.yaml", Accounts: map[string]inventory.Account{"example-user": {}}},
	}}
	return inv, map[string]confgen.Manifest{"example-server": {Exports: []string{"example-export"}}},
		map[string]confgen.Export{confgen.ExportKey("example-server", "example-export"): {}}
}

func profileDiagnostics() (*inventory.Root, map[string]confgen.Manifest, map[string]confgen.Export) {
	return &inventory.Root{Nodes: []inventory.Node{
		{ID: "host-a", Owner: "alice", Credential: "example-missing",
			Profiles: map[string]inventory.Profile{
				"example-bound":  {Bind: "127.0.0.1"},
				"example-kept":   {Deploy: map[string]any{"start": "manual"}},
				"example-keeper": {Runs: "example-server", Deploy: map[string]any{"image": "example:1", "start": "never"}},
				"example-runs":   {Runs: "example-missing", Export: "example-export"},
			}},
	}, Users: map[string]inventory.User{"alice": {}}}, nil, nil
}

func containerDiagnostics() (*inventory.Root, map[string]confgen.Manifest, map[string]confgen.Export) {
	return &inventory.Root{Nodes: []inventory.Node{
		{ID: "host-a", Containers: []inventory.ContainerNetwork{
			{}, {Name: "example-net", Subnet: "192.0.2.0/24", Gateway: "198.51.100.1"},
		}, Instances: []inventory.Instance{
			{ID: "host-a/example-d", Service: "example-server", Deploy: map[string]any{"dir": "/srv/example"}},
			{ID: "host-a/example-e", Service: "example-server", Deploy: map[string]any{"dir": "/srv/example/"}},
			{ID: "host-a/example-a", Service: "example-server", Runtime: "docker",
				Bind: "127.0.0.1", Containers: map[string]string{"example-net": "example.invalid"}},
			{ID: "host-a/example-b", Service: "example-server", Runtime: "docker",
				Containers: map[string]string{"example-net": "192.0.2.2"},
				Ports:      inventory.Ports{"web": {Number: 81, Names: []string{"same.example.com"}}}},
			{ID: "host-a/example-c", Service: "example-server", Runtime: "docker", Limits: &limits.Limits{Swap: &limits.Limit{}},
				Containers: map[string]string{"example-net": "192.0.2.3"},
				Ports:      inventory.Ports{"web": {Number: 82, Names: []string{"same.example.com"}}}},
		}},
	}, Routes: map[string]inventory.Route{
		"example-net/b": {Scope: "example-net", Hops: []string{"host-a/example-b:web"}},
		"example-net/c": {Scope: "example-net", Hops: []string{"host-a/example-c:web"}},
	}}, map[string]confgen.Manifest{"example-server": {}}, nil
}

func routeDiagnostics() (*inventory.Root, map[string]confgen.Manifest, map[string]confgen.Export) {
	hop := []string{"host-a/example:web"}
	return &inventory.Root{
		Nodes: []inventory.Node{
			{ID: "host-a", Instances: []inventory.Instance{{ID: "host-a/example", Service: "example-server", Ports: inventory.PortsOf(map[string]int{"web": 80})}}},
			{ID: "host-b"}, {ID: "host-c"},
		},
		Networks: []string{"host-b", "example-net"},
		Routes: map[string]inventory.Route{
			"example-net/entry":     {Scope: "example-net", Hops: hop},
			"host-b/entry":          {Scope: "host-b", Hops: hop},
			"host-c/entry":          {Scope: "host-c", Hops: hop},
			"example-missing/entry": {Scope: "example-missing", Hops: hop},
		},
		Users: map[string]inventory.User{"alice": {Access: []string{"example-net/entry"}, AccessWritten: []string{"@example-missing"}}},
		Sets:  map[string][]string{"example-set": {"example-missing"}},
	}, map[string]confgen.Manifest{"example-server": {}}, nil
}

func processLinkDiagnostics() (*inventory.Root, map[string]confgen.Manifest, map[string]confgen.Export) {
	return &inventory.Root{
		Nodes: []inventory.Node{
			{ID: "host-a", ProcessDecls: map[string]inventory.ProcessDecl{"example-empty": {Service: "example-server"}, "example-proc": {Service: "example-server"}},
				Instances: []inventory.Instance{
					{ID: "host-a/example-a", Name: "example-proc", Process: "example-proc", Service: "example-server", Ports: inventory.PortsOf(map[string]int{"web": 80})},
					{ID: "host-a/example-b", Process: "example-proc", Service: "example-server", Ports: inventory.PortsOf(map[string]int{"web": 80})},
				}},
			{ID: "host-b", Instances: []inventory.Instance{{ID: "host-b/example-c", Service: "example-server", Ports: inventory.PortsOf(map[string]int{"web": 80})}}},
		},
		Links: map[string]inventory.Link{"example-link": {From: "host-a/example-a", To: "host-b/example-c:web"}},
	}, map[string]confgen.Manifest{"example-server": {}}, nil
}

func networkDiagnostics() (*inventory.Root, map[string]confgen.Manifest, map[string]confgen.Export) {
	return &inventory.Root{
		Networks: []string{"example-net", "example-gateway"},
		NetworkInfo: map[string]inventory.Network{
			"example-net":     {Subnet: "192.0.2.0/24", Gateway: "198.51.100.1"},
			"example-gateway": {Gateway: "192.0.2.1"},
		},
		Hosts: map[string]inventory.Host{"host-a": {
			Endpoints: map[string]inventory.Endpoint{"example-unknown": {Address: "192.0.2.20"}},
			Attachment: inventory.Attachment{Interfaces: map[string]inventory.Interface{"example-if": {
				MAC: "example-invalid",
				Addresses: map[string]inventory.InterfaceAddress{
					"example out": {Network: "example-net", IP: "198.51.100.20"},
					"example-ip":  {Network: "example-unknown", IP: "example.invalid"},
				},
			}}},
		}},
	}, nil, nil
}

func derivedDiagnostics() (*inventory.Root, map[string]confgen.Manifest, map[string]confgen.Export) {
	return &inventory.Root{
		Nodes: []inventory.Node{
			{ID: "host-a", Instances: []inventory.Instance{
				{ID: "host-a/example-client", Service: "example-client", Dials: map[string]string{"example-fixed": "host-b/example-server:web"}},
			}},
			{ID: "host-b", Instances: []inventory.Instance{
				{ID: "host-b/example-server", Service: "example-server", Ports: inventory.PortsOf(map[string]int{"web": 80})},
			}},
			{ID: "host-c", Instances: []inventory.Instance{
				{ID: "host-c/example-exporter", Service: "example-exporter", Ports: inventory.PortsOf(map[string]int{"web": 80})},
			}, Networks: inventory.Networks{"internet": "192.0.2.30"}},
		},
		Networks: []string{"internet"}, Universal: "internet",
		Users:  map[string]inventory.User{"alice": {Access: []string{"example-route", "example-route"}}},
		Routes: map[string]inventory.Route{"example-route": {Hops: []string{"host-c/example-exporter:web"}}},
	}, map[string]confgen.Manifest{
		"example-client":   {Dials: map[string]confgen.DialDecl{"example-unknown": {Service: "example-unknown", Port: "web"}}},
		"example-server":   {},
		"example-exporter": {Exports: []string{"example-export"}},
	}, nil
}

func upstreamDiagnostics() (*inventory.Root, map[string]confgen.Manifest, map[string]confgen.Export) {
	port := func(n int) inventory.Ports { return inventory.PortsOf(map[string]int{"web": n}) }
	return &inventory.Root{
		Nodes: []inventory.Node{{ID: "host-a", Instances: []inventory.Instance{
			{ID: "host-a/example-a", Service: "example-client", Ports: port(81)},
			{ID: "host-a/example-b", Service: "example-client", Ports: port(82)},
			{ID: "host-a/example-none", Service: "example-server", Ports: port(83)},
			{ID: "host-a/example-two", Service: "example-server", Self: map[string][]string{"tls": {"main", "spare"}},
				Ports: inventory.Ports{"web": {Number: 84, Self: []string{"tls.main"}}}},
		}}},
		Routes: map[string]inventory.Route{
			"none": {Hops: []string{"host-a/example-a:web", "host-a/example-none:web"}},
			"two":  {Hops: []string{"host-a/example-b:web", "host-a/example-two:web"}},
		},
	}, map[string]confgen.Manifest{
		"example-client": {Template: "t", Upstream: confgen.UpstreamDecls{confgen.UpstreamCertificate: {}}},
		"example-server": {Template: "t", Self: confgen.SelfDecls{"tls": {Secret: confgen.Secret{Kind: confgen.KindCertificate}, Set: true}}},
	}, nil
}

func issueMessages(issues []Issue) []string {
	out := make([]string, len(issues))
	for i, issue := range issues {
		out[i] = issue.Message
	}
	return out
}
