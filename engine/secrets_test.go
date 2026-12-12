package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
	"github.com/d0u9/rhumb/secretstore"
)

func testInventory() (*inventory.Root, map[string]confgen.Manifest) {
	inv := &inventory.Root{
		Nodes: []inventory.Node{
			{
				ID:       "srv",
				Networks: inventory.Networks{"internet": "203.0.113.10"},
				Instances: []inventory.Instance{
					{ID: "srv/ss-srv", Service: "ssserver", Ports: inventory.PortsOf(map[string]int{"main": 38250})},
				},
			},
			{ID: "laptop", Owner: "dana"},
		},
		Users: map[string]inventory.User{
			"dana": {Access: []string{"sea"}},
		},
		Routes:    map[string]inventory.Route{"sea": {Hops: []string{"srv/ss-srv:main"}}},
		Networks:  []string{"internet"},
		Universal: "internet",
	}
	manifests := map[string]confgen.Manifest{
		"ssserver": {
			Secret:   confgen.Secret{Kind: "base64", Bytes: 32},
			Auth:     confgen.AuthPerPrincipal,
			Exports:  []string{"ss-json"},
			Template: "t",
		},
		"ss-json": {Auth: confgen.AuthNone, Template: "t"},
	}
	return inv, manifests
}

func mustDerive(t *testing.T, inv *inventory.Root, manifests map[string]confgen.Manifest) *derive.Model {
	t.Helper()
	graph := resolve.Resolve(inv)
	m, err := derive.Derive(graph, manifests)
	if err != nil {
		t.Fatalf("Derive: %v", err)
	}
	return m
}

func TestImpliedPaths_OnePerPrincipalGrant(t *testing.T) {
	inv, manifests := testInventory()
	model := mustDerive(t, inv, manifests)

	paths := ImpliedSecrets(model)
	if len(paths) != 1 {
		t.Fatalf("ImpliedPaths = %+v, want 1", paths)
	}
	p := paths[0]
	if p.Instance != "srv/ss-srv" || p.Port != "main" || p.Group != "dana" || p.Name != "default" {
		t.Fatalf("path = %+v, want ss-srv/main/dana/default", p)
	}
	if p.String() != filepath.Join("srv", "ss-srv", "main", "dana", "default") {
		t.Fatalf("String() = %q", p.String())
	}
}

// TestImpliedPaths_Own covers a role's own list: each name is implied once
// per instance of that role, regardless of how many ports or grants the
// instance has.
func TestImpliedPaths_Own(t *testing.T) {
	inv, manifests := testInventory()
	role := manifests["ssserver"]
	role.Self = confgen.SelfDecls{"psk": {}}
	manifests["ssserver"] = role
	model := mustDerive(t, inv, manifests)

	paths := ImpliedSecrets(model)
	var own *secretstore.Path
	for i := range paths {
		if paths[i].Port == secretstore.SelfPort {
			own = &paths[i]
		}
	}
	if own == nil {
		t.Fatalf("ImpliedPaths = %+v, want an own/psk path", paths)
	}
	if own.Instance != "srv/ss-srv" || own.Name != "psk" || own.Group != "" {
		t.Fatalf("own path = %+v, want ss-srv/self/psk", own)
	}
	if own.String() != filepath.Join("srv", "ss-srv", "self", "psk") {
		t.Fatalf("String() = %q", own.String())
	}
}

// TestImpliedPaths_InstanceNarrowsItsOwnSecrets covers the difference between
// a service's list and what one instance of it holds: a paste bin with no
// admin interface should not be handed the two passwords guarding one.
func TestImpliedPaths_InstanceNarrowsItsOwnSecrets(t *testing.T) {
	inv, manifests := testInventory()
	ss := manifests["ssserver"]
	ss.Self = confgen.SelfDecls{"psk": {}, "admin_password": {}}
	manifests["ssserver"] = ss

	// Unwritten: every name the service declares.
	all := selfNames(ImpliedSecrets(mustDerive(t, inv, manifests)))
	if len(all) != 2 {
		t.Fatalf("self paths = %v, want both of the service's own secrets", all)
	}

	// Narrowed to one.
	inv.Nodes[0].Instances[0].Self = map[string][]string{"psk": nil}
	one := selfNames(ImpliedSecrets(mustDerive(t, inv, manifests)))
	if len(one) != 1 || one[0] != "psk" {
		t.Fatalf("self paths = %v, want only the narrowed name", one)
	}

	// Written empty: none of them. That is a different statement from
	// saying nothing, so it is not read as "all of them".
	inv.Nodes[0].Instances[0].Self = map[string][]string{}
	none := selfNames(ImpliedSecrets(mustDerive(t, inv, manifests)))
	if len(none) != 0 {
		t.Fatalf("self paths = %v, want none", none)
	}
}

func selfNames(paths []secretstore.Path) []string {
	var out []string
	for _, p := range paths {
		if p.Port == secretstore.SelfPort {
			out = append(out, p.Name)
		}
	}
	slices.Sort(out)
	return out
}

// TestImpliedPaths_SetAndFields covers a name that is a family of values, a
// name made of several fields, and one that is both: the tree is a name, a
// key and a field deep, and nothing deeper.
func TestImpliedPaths_SetAndFields(t *testing.T) {
	inv, manifests := testInventory()
	ss := manifests["ssserver"]
	ss.Self = confgen.SelfDecls{
		"psk":     {Set: true},
		"tls":     {Fields: map[string]confgen.Secret{"cert": {}, "key": {}}},
		"account": {Set: true, Fields: map[string]confgen.Secret{"uuid": {}, "password": {}}},
	}
	manifests["ssserver"] = ss
	inst := &inv.Nodes[0].Instances[0]
	port := inst.Ports["main"]
	port.Self = []string{"psk.users"}
	inst.Ports["main"] = port
	inst.Self = map[string][]string{"psk": {"users", "relays"}, "account": {"main"}, "tls": nil}

	var got []string
	for _, p := range ImpliedSecrets(mustDerive(t, inv, manifests)) {
		if p.Port == secretstore.SelfPort {
			got = append(got, filepath.ToSlash(p.String()))
		}
	}
	want := []string{
		"srv/ss-srv/self/account/main/password",
		"srv/ss-srv/self/account/main/uuid",
		"srv/ss-srv/self/psk/relays",
		"srv/ss-srv/self/psk/users",
		"srv/ss-srv/self/tls/cert",
		"srv/ss-srv/self/tls/key",
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("self paths = %v, want %v", got, want)
	}
}

// TestGenerate_OpaqueIsNeverGenerated pins the one shape rhumb refuses to
// invent: a private key or a certificate is nothing a random string can
// stand in for, so its path stays missing until someone writes it.
func TestGenerate_OpaqueIsNeverGenerated(t *testing.T) {
	inv, manifests := testInventory()
	ss := manifests["ssserver"]
	ss.Self = confgen.SelfDecls{
		"psk":     {},
		"tls_key": {Secret: confgen.Secret{Kind: confgen.KindOpaque}},
	}
	manifests["ssserver"] = ss
	implied := ImpliedSecrets(mustDerive(t, inv, manifests))

	root := t.TempDir()
	graph := resolve.Resolve(inv)
	if err := GenerateSecrets(root, implied, graph, manifests); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "srv", "ss-srv", "self", "psk")); err != nil {
		t.Fatalf("psk was not generated: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "srv", "ss-srv", "self", "tls_key")); !os.IsNotExist(err) {
		t.Fatalf("tls_key = %v, want an opaque value left for someone to write", err)
	}
	res, err := secretstore.Sync(root, implied)
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if len(res.Missing) != 1 || res.Missing[0].Name != "tls_key" {
		t.Fatalf("Sync missing = %v, want the opaque value reported", res.Missing)
	}
}

// A link port on a forwarding service authenticates by link.to, though the
// service's own auth is none; renaming the link moves nothing.
func TestImpliedPaths_LinkPort(t *testing.T) {
	root := filepath.Join("..", "docs", "fixtures", "reverse-exit", "conf")
	inv, err := inventory.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	cg, err := confgen.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	manifests := map[string]confgen.Manifest{}
	for _, s := range cg.Services {
		manifests[s.Name] = s.Manifest
	}
	paths := func() []string {
		graph := resolve.Resolve(inv)
		model, err := derive.Derive(graph, manifests)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, p := range ImpliedSecrets(model) {
			out = append(out, p.String())
		}
		return out
	}
	want := []string{"home/ss-home/users/alice/default", "nce/relay-nce/agents/home/home/agent-home/default"}
	if got := paths(); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("paths = %v, want %v", got, want)
	}
	inv.Links["renamed"] = inv.Links["home-nce"]
	delete(inv.Links, "home-nce")
	if got := paths(); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("after rename, paths = %v, want %v", got, want)
	}
}

func TestSelfSecretsTreeOrder(t *testing.T) {
	manifest := confgen.Manifest{Self: confgen.SelfDecls{
		"plain":  {},
		"record": {Fields: map[string]confgen.Secret{"password": {}, "name": {}}},
		"set":    {Set: true},
	}}
	inst := inventory.Instance{ID: "node-1/app", Self: map[string][]string{"plain": nil, "record": nil, "set": {"bob", "alice"}}}
	var got []string
	for _, p := range SelfSecrets(manifest, "node-2/app", inst.Program) {
		got = append(got, filepath.ToSlash(p.String()))
	}
	want := []string{"node-2/app/self/plain", "node-2/app/self/record/name", "node-2/app/self/record/password", "node-2/app/self/set/alice", "node-2/app/self/set/bob"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("SelfSecrets=%v, want %v", got, want)
	}
}

func TestSecretShapeSelection(t *testing.T) {
	inv := &inventory.Root{Nodes: []inventory.Node{{ID: "node-1", Instances: []inventory.Instance{{ID: "node-1/app", Service: "example"}}}}}
	manifests := map[string]confgen.Manifest{"example": {
		Secret: confgen.Secret{Kind: "base64", Bytes: 16},
		Self: confgen.SelfDecls{
			"fallback": {},
			"own":      {Secret: confgen.Secret{Kind: "printable", Bytes: 12}},
			"record":   {Fields: map[string]confgen.Secret{"opaque": {Kind: confgen.KindOpaque}, "value": {Kind: "base64", Bytes: 8}}},
		},
	}}
	for _, tc := range []struct {
		name, field string
		port        string
		want        confgen.Secret
		generated   bool
	}{
		{port: "users", want: confgen.Secret{Kind: "base64", Bytes: 16}, generated: true},
		{port: secretstore.SelfPort, name: "fallback", want: confgen.Secret{Kind: "base64", Bytes: 16}, generated: true},
		{port: secretstore.SelfPort, name: "own", want: confgen.Secret{Kind: "printable", Bytes: 12}, generated: true},
		{port: secretstore.SelfPort, name: "record", field: "opaque", want: confgen.Secret{Kind: confgen.KindOpaque}},
		{port: secretstore.SelfPort, name: "record", field: "value", want: confgen.Secret{Kind: "base64", Bytes: 8}, generated: true},
	} {
		p := secretstore.Path{Instance: "node-1/app", Port: tc.port, Name: tc.name, Field: tc.field}
		graph := resolve.Resolve(inv)
		shape, generated := SecretShape(graph, manifests, p)
		if shape != tc.want || generated != tc.generated {
			t.Fatalf("%s: shape=%+v,%v; want %+v,%v", p, shape, generated, tc.want, tc.generated)
		}
	}
}

func TestPrincipalAtInvertsAccessPath(t *testing.T) {
	l, err := Load(filepath.Join("..", "docs", "fixtures", "reverse-exit", "conf"))
	if err != nil {
		t.Fatal(err)
	}
	m := Renderer{Data: l}
	n := 0
	for a := range m.Data.Derived.Accesses() {
		n++
		got, ok := PrincipalAt(m.Data.Derived, AccessPath(a))
		if !ok || got.ID != a.Principal.ID {
			t.Errorf("PrincipalAt(%s) = %v, %v; want %s", AccessPath(a), got, ok, a.Principal.ID)
		}
	}
	if n == 0 {
		t.Fatal("fixture grants nothing")
	}
	if _, ok := PrincipalAt(m.Data.Derived, secretstore.Path{Instance: "srv/none", Port: "x", Group: "g", Name: "default"}); ok {
		t.Error("a path nothing grants has a principal")
	}
}
