package derive

import (
	"slices"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/internal/platform"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

func ingressFixture() *inventory.Root {
	front := inventory.Instance{Program: inventory.Program{ID: "a/front", Service: "proxy", Ports: inventory.Ports{"in": {Number: 443, Published: "front.example.com"}}}, ActiveIngress: "a/front"}
	other := inventory.Instance{Program: inventory.Program{ID: "b/other", Service: "proxy", Ports: inventory.Ports{"in": {Number: 443}}}, IngressSource: front.ID}
	app := inventory.Instance{Program: inventory.Program{ID: "a/app", Service: "app", Ports: inventory.Ports{"web": {Number: 8010, Published: "app.example.com"}}}}
	independent := inventory.Instance{Program: inventory.Program{ID: "a/file", Service: "app", Ports: inventory.Ports{"web": {Number: 8050, Published: "file.example.com"}}}}
	return &inventory.Root{Networks: []string{"lan"}, Nodes: []inventory.Node{
		{ID: "a", Networks: inventory.Networks{"lan": "192.0.2.1"}, Instances: []inventory.Instance{front, app, independent}},
		{ID: "b", Networks: inventory.Networks{"lan": "192.0.2.2"}, Instances: []inventory.Instance{other}},
	}, Routes: map[string]inventory.Route{"site": {Hops: []string{"a/front:in", "a/app:web"}}}}
}

func ingressModel(inv *inventory.Root) (*Model, error) {
	return Derive(resolve.Resolve(inv), map[string]confgen.Manifest{"proxy": {Downstreams: confgen.DownstreamsMany, Auth: confgen.AuthNone}, "app": {Auth: confgen.AuthNone}})
}

func TestIngressSelection(t *testing.T) {
	inv := ingressFixture()
	for id, want := range map[string]string{"a/front": "A 192.0.2.1", "b/other": "A 192.0.2.2"} {
		inv.Nodes[0].Instances[0].ActiveIngress = id
		m, err := ingressModel(inv)
		if err != nil {
			t.Fatal(err)
		}
		tables, issues := m.Names()
		got := dnsValues(tables["lan"])
		if len(issues) > 0 || got["app.example.com"] != want || got["front.example.com"] != want || got["file.example.com"] != "A 192.0.2.1" {
			t.Fatal(got, issues)
		}
		rules := m.ProxyDownstreams("b/other")
		if len(rules) != 1 || rules[0].Address != "" || rules[0].To.Instance != "" || rules[0].Port != 0 || m.PublicName("b/other", "in") != "front.example.com" {
			t.Fatal(rules)
		}
		if primary := m.ProxyDownstreams("a/front"); len(primary) != 1 || primary[0].Port != 8010 {
			t.Fatal(primary)
		}
	}
}

func TestIngressBinding(t *testing.T) {
	inv := ingressFixture()
	target := inventory.Instance{Program: inventory.Program{ID: "b/local", Service: "app", Ports: inventory.Ports{"web": {Number: 9000}}}, BackendFor: "a/app"}
	inv.Nodes[1].Instances = append(inv.Nodes[1].Instances, target)
	m, err := ingressModel(inv)
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Mappings("b/local")["web"].Addresses; len(got) != 1 || got[0] != PublishLoopback {
		t.Fatal(got)
	}
	rules := m.ProxyDownstreams("b/other")
	if len(rules) != 1 || rules[0].To.Instance != "b/local" || rules[0].Port != 9000 || rules[0].Address != "127.0.0.1" {
		t.Fatal(rules)
	}
	for _, bad := range []func(*inventory.Root){
		func(r *inventory.Root) { r.Nodes[0].Instances[0].ActiveIngress = "a/app" },
		func(r *inventory.Root) { r.Nodes[1].Instances[0].IngressSource = "a/missing" },
		func(r *inventory.Root) { r.Nodes[1].Instances[1].BackendFor = "a/missing" },
		func(r *inventory.Root) { r.Nodes[1].Instances[1].Ports = nil },
	} {
		invalid := inv.Clone()
		bad(invalid)
		if _, err := ingressModel(invalid); err == nil {
			t.Error("accepted invalid ingress")
		}
	}
}

func TestLocalIngressBridge(t *testing.T) {
	inv := ingressFixture()
	n := &inv.Nodes[1]
	n.Containers = []inventory.ContainerNetwork{{Name: "bridge", Subnet: "10.0.0.0/24"}}
	n.Instances[0].Runtime, n.Instances[0].Containers = platform.Docker, map[string]string{"bridge": ""}
	n.Instances = append(n.Instances, inventory.Instance{BackendFor: "a/app", Program: inventory.Program{
		ID: "b/worker", Service: "app", Runtime: platform.Docker, Ports: inventory.Ports{"web": {Number: 8020}}, Containers: map[string]string{"bridge": ""},
	}})
	m, err := ingressModel(inv)
	if err != nil {
		t.Fatal(err)
	}
	rules := m.ProxyDownstreams("b/other")
	if len(rules) != 1 || rules[0].Address != "worker" || rules[0].Container != "bridge" {
		t.Fatal(rules)
	}
	if got := m.Mappings("b/worker")["web"].Addresses; len(got) != 0 {
		t.Fatal(got)
	}
	n.Instances[1].Containers = nil
	if _, err := ingressModel(inv); err == nil {
		t.Fatal("accepted unreachable local backend")
	}
}

func TestSharedEntryScopes(t *testing.T) {
	inv := ingressFixture()
	inv.Nodes[1].Instances[0].Ports["admin"] = inventory.Port{Number: 8000}
	inv.Routes = map[string]inventory.Route{
		"lan/site":  {Scope: "lan", Hops: []string{"a/front:in", "a/app:web"}},
		"lan/front": {Scope: "lan", Hops: []string{"a/front:in"}},
		"b/admin":   {Scope: "b", Hops: []string{"b/other:admin"}},
	}
	m, err := ingressModel(inv)
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Mappings("b/other")["admin"].Addresses; !slices.Equal(got, []string{PublishLoopback}) {
		t.Fatal(got)
	}
	scopes := m.PublishedScopes("b/other", "in", "front.example.com")
	if len(scopes) != 1 || scopes[0].Name != "lan" {
		t.Fatal(scopes)
	}
	first := m.ProxyDownstreams("b/other")
	first[0].Scopes[0].Name = "changed"
	if m.ProxyDownstreams("b/other")[0].Scopes[0].Name != "lan" {
		t.Fatal("scope escaped read model")
	}
	inv.Nodes[1].Networks = inventory.Networks{"lab": "198.51.100.1"}
	if _, err := ingressModel(inv); err == nil {
		t.Fatal("published an unavailable network")
	}
}

func TestSharedRouteIdentity(t *testing.T) {
	inv := ingressFixture()
	inv.Nodes[1].Instances = append(inv.Nodes[1].Instances, inventory.Instance{
		Program: inventory.Program{ID: "b/worker", Service: "app", Ports: inventory.Ports{"web": {Number: 9000}}}, BackendFor: "a/app"})
	inv.Routes = map[string]inventory.Route{}
	for _, id := range []string{"one", "two"} {
		inv.Routes[id] = inventory.Route{Hops: []string{"a/front:in", "a/app:web"}, Name: "front.example.com"}
	}
	m, err := ingressModel(inv)
	if err != nil {
		t.Fatal(err)
	}
	if got := m.ProxyDownstreams("b/other"); len(got) != 1 {
		t.Fatal(got)
	}
	for _, id := range []string{"one", "two"} {
		if e, ok := m.EdgeOn(id, "b/other"); !ok || e.To.Instance != "b/worker" {
			t.Fatal(id, e)
		}
	}
	if got := m.PublicName("b/worker", "web"); got != "front.example.com" {
		t.Fatal(got)
	}
}

func TestSharedDNSSelection(t *testing.T) {
	inv := ingressFixture()
	inv.Nodes[0].Instances[0].ActiveIngress = "b/other"
	inv.Routes["site"] = inventory.Route{Hops: []string{"a/front:in", "a/app:web", "a/file:web"}}
	inv.Routes["direct"] = inventory.Route{Hops: []string{"a/file:web"}}
	m, err := ingressModel(inv)
	if err != nil {
		t.Fatal(err)
	}
	tables, issues := m.Names()
	got := dnsValues(tables["lan"])
	if len(issues) > 0 || got["file.example.com"] != "A 192.0.2.1" || got["app.example.com"] != "A 192.0.2.2" {
		t.Fatal(got, issues)
	}
	for _, entry := range m.RouteEntrances("a/app", "web") {
		if entry.Node != "b" {
			t.Fatal(entry)
		}
	}
	inv.Nodes[0].Instances = append(inv.Nodes[0].Instances, inventory.Instance{Program: inventory.Program{ID: "a/another", Service: "proxy", Ports: inventory.Ports{"in": {Number: 8443}}}})
	inv.Routes["other"] = inventory.Route{Hops: []string{"a/another:in", "a/app:web"}}
	if _, err := ingressModel(inv); err == nil {
		t.Fatal("accepted competing DNS owners")
	}
}

func TestInvalidSharedPort(t *testing.T) {
	for _, p := range []inventory.Port{{Number: 8443}, {Number: 443, Protocol: "udp"}} {
		inv := ingressFixture()
		inv.Nodes[1].Instances[0].Ports["in"] = p
		if _, err := ingressModel(inv); err == nil {
			t.Fatal("accepted", p)
		}
	}
}

func TestInvalidSharedBackend(t *testing.T) {
	for _, kind := range []string{"loop", "caller", "authentication", "auth-mismatch", "protocol", "chain"} {
		t.Run(kind, func(t *testing.T) {
			inv := ingressFixture()
			gateway := confgen.Manifest{Downstreams: confgen.DownstreamsMany, Auth: confgen.AuthNone}
			backend := confgen.Manifest{Auth: confgen.AuthNone}
			original := backend
			want := "shared backend must terminate route"
			worker := inventory.Instance{Program: inventory.Program{ID: "b/worker", Service: "worker", Ports: inventory.Ports{"web": {Number: 8020}}}, BackendFor: "a/app"}
			switch kind {
			case "loop":
				worker.IngressSource = "a/front"
				worker.Service = "proxy"
				worker.Ports["in"] = inventory.Port{Number: 443}
			case "caller":
				backend.Identity = confgen.IdentityCaller
			case "authentication":
				gateway.Identity = confgen.IdentityCaller
				original.Auth = confgen.AuthPerPrincipal
				backend.Auth = confgen.AuthPerPrincipal
				want = "cannot project caller credentials"
			case "auth-mismatch":
				backend.Auth = confgen.AuthPerPrincipal
				want = "incompatible backend authentication"
			case "chain":
				inv.Routes["site"] = inventory.Route{Hops: []string{"a/front:in", "a/app:web", "a/file:web"}}
				want = "cannot truncate route"
			case "protocol":
				want = "incompatible backend port"
				worker.Ports["web"] = inventory.Port{Number: 8020, Protocol: "udp"}
			}
			inv.Nodes[1].Instances = append(inv.Nodes[1].Instances, worker)
			if _, err := Derive(resolve.Resolve(inv), map[string]confgen.Manifest{"proxy": gateway, "worker": backend, "app": original}); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("want %q, got %v", want, err)
			}
		})
	}
}

func TestSharedExplicitNameLeavesDirectNamesAlone(t *testing.T) {
	inv := ingressFixture()
	inv.Nodes[0].Instances[0].ActiveIngress = "b/other"
	inv.Nodes[0].Instances[1].Ports["web"] = inventory.Port{Number: 8010, Published: "app.example.com", Names: []string{"app.example.com", "local.example.com"}}
	inv.Routes["site"] = inventory.Route{Name: "front.example.com", Hops: []string{"a/front:in", "a/app:web"}}
	inv.Routes["direct"] = inventory.Route{Hops: []string{"a/app:web"}}
	m, err := ingressModel(inv)
	if err != nil {
		t.Fatal(err)
	}
	tables, issues := m.Names()
	got := dnsValues(tables["lan"])
	if len(issues) > 0 || got["front.example.com"] != "A 192.0.2.2" || got["app.example.com"] != "A 192.0.2.1" || got["local.example.com"] != "A 192.0.2.1" {
		t.Fatal(got, issues)
	}
	for _, entry := range m.RouteEntrances("a/app", "web") {
		if entry.Node != "a" {
			t.Fatal(entry)
		}
	}
}
