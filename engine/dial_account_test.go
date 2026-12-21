package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/validate"
)

// dialAccountRoot is a broker and two clients dialling it by type on one
// node, on a shared container network or as host processes, and a person
// granted the broker's port by a route. auth is the broker's; credential,
// unless empty, is the clients' declared dial credential.
func dialAccountRoot(t *testing.T, auth string, containers bool, credential string) (Loaded, Renderer, string) {
	t.Helper()
	root := t.TempDir()
	write := func(path, body string) {
		t.Helper()
		p := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("services/broker/confgen.yaml", `
auth: `+auth+`
template: templates/broker.tmpl
defaults: document
output: accounts.txt
secret:
  kind: base64
  bytes: 32
`)
	write("services/broker/defaults.yaml", "{}\n")
	write("services/broker/templates/broker.tmpl",
		"{{ range principals \"mqtt\" }}{{ .Name }}={{ .Secret }}\n{{ end }}")
	dial := "{service: broker, port: mqtt}"
	if credential != "" {
		dial = "{service: broker, port: mqtt, credential: " + credential + "}"
	}
	write("services/mqtt-client/confgen.yaml", `
auth: none
template: templates/client.tmpl
defaults: document
output: client.txt
dials:
  mqtt: `+dial+`
`)
	write("services/mqtt-client/defaults.yaml", "{}\n")
	write("services/mqtt-client/templates/client.tmpl",
		"{{ with dial \"mqtt\" }}{{ .Address }}:{{ .Number }} {{ .Account }} {{ .Secret }}{{ end }}\n")
	node := `
id: srv
host: host-a
instances:
  - id: broker-01
    service: broker
    ports:
      mqtt: 1883
  - id: app-01
    service: mqtt-client
  - id: hub-01
    service: mqtt-client
`
	if containers {
		node = strings.Replace(node, "instances:", "runtime: docker\ncontainers:\n  - {name: mqtt, subnet: \"10.0.0.0/24\", gateway: \"10.0.0.1\"}\ninstances:", 1)
		node = strings.ReplaceAll(node, "    service: ", "    containers: {mqtt: \"\"}\n    service: ")
	}
	write("nodes/srv.yaml", node)
	write("routes.yaml", "routes:\n  mqtt:\n    hops: [srv/broker-01:mqtt]\n")
	write("users.yaml", "users:\n  yak:\n    devices: none\n    access: [mqtt]\n")
	write("networks.yaml", "networks: [{name: internet}]\nuniversal: internet\n")
	write("hosts.yaml", "hosts: {host-a: {endpoints: {internet: {address: 203.0.113.10}}}}\n")

	secrets := t.TempDir()
	for group, v := range map[string]string{"srv/app-01": "app-secret", "srv/hub-01": "hub-secret", "yak": "yak-secret"} {
		p := filepath.Join(secrets, "srv", "broker-01", "mqtt", group, "default")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	l, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if issues := validate.Check(CheckInput(l)); len(issues) != 0 {
		t.Fatalf("issues = %v", issues)
	}
	return l, Renderer{Data: l, RootPath: root, Secrets: SecretsAt(secrets)}, secrets
}

func renderOne(t *testing.T, m Renderer, id string) string {
	t.Helper()
	out, err := m.RenderTarget(id)
	if err != nil {
		t.Fatalf("%s: %v", id, err)
	}
	if len(out) != 1 {
		t.Fatalf("%s: %d files", id, len(out))
	}
	return string(out[0].Bytes)
}

// A dial into a port that authenticates per principal is the caller's own
// account there, keyed by its flat id. Each client reads only its own; the
// broker lists every client's beside the person a route grants.
func TestDial_AccountOnAuthenticatingPort(t *testing.T) {
	l, m, secrets := dialAccountRoot(t, "per-principal", true, "")

	if got, want := renderOne(t, m, "srv/broker-01"), "srv-app-01=app-secret\nsrv-hub-01=hub-secret\nyak-default=yak-secret\n"; got != want {
		t.Fatalf("broker = %q, want %q", got, want)
	}
	if got, want := renderOne(t, m, "srv/app-01"), "broker-01:1883 srv-app-01 app-secret\n"; got != want {
		t.Fatalf("app = %q, want %q", got, want)
	}
	if got, want := renderOne(t, m, "srv/hub-01"), "broker-01:1883 srv-hub-01 hub-secret\n"; got != want {
		t.Fatalf("hub = %q, want %q", got, want)
	}

	// Secret sync and --check see each client's account as any grant's.
	implied := map[string]bool{}
	for _, p := range ImpliedSecrets(l.Derived) {
		implied[p.Instance+"/"+p.Port+"/"+p.Group] = true
	}
	for _, group := range []string{"srv/app-01", "srv/hub-01", "yak"} {
		if !implied["srv/broker-01/mqtt/"+group] {
			t.Fatalf("implied paths lack %s: %v", group, implied)
		}
	}

	// A missing account fails the render naming the dial.
	if err := os.Remove(filepath.Join(secrets, "srv", "broker-01", "mqtt", "srv", "hub-01", "default")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RenderTarget("srv/hub-01"); err == nil || !strings.Contains(err.Error(), `dial "mqtt"`) {
		t.Fatalf("hub without its account: err = %v", err)
	}
}

// Host processes on one node dial loopback, with the same accounts.
func TestDial_AccountOverLoopback(t *testing.T) {
	_, m, _ := dialAccountRoot(t, "per-principal", false, "")
	if got, want := renderOne(t, m, "srv/app-01"), "127.0.0.1:1883 srv-app-01 app-secret\n"; got != want {
		t.Fatalf("app = %q, want %q", got, want)
	}
}

func TestDial_TargetValues(t *testing.T) {
	_, r, _ := dialAccountRoot(t, "per-principal", false, "")
	nodePath := filepath.Join(r.RootPath, "nodes", "srv.yaml")
	node, err := os.ReadFile(nodePath)
	if err != nil {
		t.Fatal(err)
	}
	nodeText := strings.Replace(string(node), "    service: broker", "    service: broker\n    values: {acl: {srv-app-01: publish, srv-hub-01: read}}", 1)
	nodeText = strings.Replace(nodeText, "  - id: hub-01\n    service: mqtt-client", "  - id: hub-01\n    service: mqtt-client\n    dials: {mqtt: broker-01:mqtt}", 1)
	manifestPath := filepath.Join(r.RootPath, "services", "mqtt-client", "confgen.yaml")
	manifest, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	manifestText := strings.Replace(string(manifest), "port: mqtt}", "port: mqtt, values: {}}", 1)
	for path, content := range map[string]string{
		nodePath:     nodeText,
		manifestPath: manifestText,
		filepath.Join(r.RootPath, "services", "broker", "defaults.yaml"):                 "acl: {srv-app-01: default}\n",
		filepath.Join(r.RootPath, "services", "mqtt-client", "templates", "client.tmpl"): `{{ with dial "mqtt" }}{{ $acl := .Values.acl }}{{ index $acl .Account }}{{ end }}`,
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r.Data, err = Load(r.RootPath)
	if err != nil {
		t.Fatal(err)
	}
	if issues := validate.Check(CheckInput(r.Data)); len(issues) != 0 {
		t.Fatalf("issues = %v", issues)
	}
	for id, want := range map[string]string{"srv/app-01": "publish", "srv/hub-01": "read"} {
		if got := renderOne(t, r, id); got != want {
			t.Fatalf("%s: %q, want %q", id, got, want)
		}
	}
}

// A dial into a port that authenticates nobody grants nothing, and a
// template reading its secret fails rather than rendering an empty one.
func TestDial_NoAccountOnUnauthenticatedPort(t *testing.T) {
	l, m, _ := dialAccountRoot(t, "none", true, "")
	for g := range l.Derived.Accesses() {
		if g.Principal.ID == "srv/app-01" || g.Principal.ID == "srv/hub-01" {
			t.Fatalf("grant from a dial into an unauthenticated port: %+v", g)
		}
	}
	if _, err := m.RenderTarget("srv/app-01"); err == nil || !strings.Contains(err.Error(), "does not authenticate per principal") {
		t.Fatalf("err = %v, want no account", err)
	}
}

// A dial its service declares with credential none is only an address: the
// broker lists only the person, the clients' secrets are no longer implied,
// and a client reading .Secret fails as at a port authenticating nobody.
func TestDial_CredentialNoneIsAddressOnly(t *testing.T) {
	l, m, _ := dialAccountRoot(t, "per-principal", true, "none")
	if got, want := renderOne(t, m, "srv/broker-01"), "yak-default=yak-secret\n"; got != want {
		t.Fatalf("broker = %q, want %q", got, want)
	}
	for _, p := range ImpliedSecrets(l.Derived) {
		if p.Group != "yak" {
			t.Fatalf("implied secret from an address-only dial: %s", p)
		}
	}
	if _, err := m.RenderTarget("srv/app-01"); err == nil || !strings.Contains(err.Error(), "uses no credential") {
		t.Fatalf("err = %v, want no account", err)
	}
	for _, id := range []string{"srv/app-01", "srv/hub-01"} {
		hop, ok := l.Derived.Dials(id)["mqtt"]
		if !ok || hop.Instance != "srv/broker-01" || hop.Port != "mqtt" {
			t.Fatalf("%s dial = %+v,%v; want the broker's port", id, hop, ok)
		}
	}
}

// credential none at a port that authenticates nobody changes nothing and
// is no error: the root still passes validate.Check in dialAccountRoot.
func TestDial_CredentialNoneOnUnauthenticatedPort(t *testing.T) {
	l, _, _ := dialAccountRoot(t, "none", true, "none")
	if got := len(ImpliedSecrets(l.Derived)); got != 0 {
		t.Fatalf("implied secrets = %d, want 0", got)
	}
}

func TestRenderRejectsMissingDialEvenWhenTemplateDoesNotReadIt(t *testing.T) {
	_, r, _ := dialAccountRoot(t, "none", false, "")
	nodePath := filepath.Join(r.RootPath, "nodes", "srv.yaml")
	source, err := os.ReadFile(nodePath)
	if err != nil {
		t.Fatal(err)
	}
	old := "    service: mqtt-client"
	changed := strings.Replace(string(source), old, old+"\n    dials: {mqtt: missing-example:main}", 1)
	if err := os.WriteFile(nodePath, []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.RootPath, "services", "mqtt-client", "templates", "client.tmpl"), []byte("example\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.Data, err = Load(r.RootPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.RenderTarget("srv/app-01"); err == nil || !strings.Contains(err.Error(), "missing-example") {
		t.Fatalf("want unresolved dial, got %v", err)
	}
}
