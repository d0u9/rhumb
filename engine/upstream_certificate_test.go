package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/secretstore"
	"github.com/d0u9/rhumb/validate"
)

// certificateRoot is a server and a proxy each holding a certificate, a relay
// that forwards, a server holding none, and a client in front of each path.
func certificateRoot(t *testing.T, declared string) (Loaded, Renderer) {
	t.Helper()
	root, secrets := t.TempDir(), t.TempDir()
	write := func(path, body string) {
		t.Helper()
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const renders = "defaults: document\noutput: out.txt\ntemplate: out.tmpl\n"
	write("services/client/confgen.yaml", "auth: none\nupstream: {certificate: "+declared+"}\n"+renders)
	write("services/client/out.tmpl", "{{ with (upstream).Certificate }}{{ certFingerprint . }}{{ else }}none{{ end }}")
	write("services/server/confgen.yaml", "auth: none\nself: {tls: {kind: certificate, set: true}}\n"+renders)
	write("services/server/out.tmpl", "server")
	write("services/relay/confgen.yaml", "auth: none\nforwards: true\n"+renders)
	write("services/relay/out.tmpl", "relay")
	write("services/proxy/confgen.yaml", "auth: none\nidentity: caller\nself: {front: {kind: certificate}}\n"+renders)
	write("services/proxy/out.tmpl", "proxy")
	write("nodes/node-1.yaml", `
id: node-1
host: host-a
instances:
  - {id: direct, service: client, ports: {in: 1001}}
  - {id: relayed, service: client, ports: {in: 1002}}
  - {id: proxied, service: client, ports: {in: 1003}}
  - {id: plain, service: client, ports: {in: 1004}}
  - {id: relay, service: relay, ports: {in: 1005}}
  - {id: proxy, service: proxy, ports: {in: 1006}}
  - {id: server, service: server, ports: {in: 1007}, self: {tls: [main]}}
  - {id: bare, service: server, ports: {in: 1008}}
`)
	write("services/server/exports/share/confgen.yaml", "defaults: document\noutput: share.txt\ntemplate: share.tmpl\nupstream: {certificate: {}}\n")
	write("services/server/exports/share/share.tmpl", "{{ certFingerprint (upstream).Certificate }}")
	write("networks.yaml", "networks: [{name: lan}]\nuniversal: lan\n")
	write("hosts.yaml", "hosts: {host-a: {endpoints: {lan: {address: 192.0.2.1}}}}\n")
	write("users.yaml", "users: {alice: {devices: none, access: [shared, shared-relayed], export: share}}\n")
	write("routes.yaml", `
routes:
  direct: {hops: ["node-1/direct:in", "node-1/server:in"]}
  relayed: {hops: ["node-1/relayed:in", "node-1/relay:in", "node-1/server:in"]}
  proxied: {hops: ["node-1/proxied:in", "node-1/proxy:in", "node-1/server:in"]}
  plain: {hops: ["node-1/plain:in", "node-1/bare:in"]}
  shared: {hops: ["node-1/server:in"]}
  shared-relayed: {hops: ["node-1/relay:in", "node-1/server:in"]}
`)
	l, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := GenerateSecrets(secrets, ImpliedSecrets(l.Derived), l.Derived, l.Manifests); err != nil {
		t.Fatal(err)
	}
	return l, Renderer{Data: l, RootPath: root, Secrets: SecretsAt(secrets)}
}

func certificateOf(t *testing.T, m Renderer, path string) string {
	t.Helper()
	segments := strings.Split(path, "/")
	p := secretstore.Path{Instance: "node-1/" + segments[0], Port: secretstore.SelfPort, Name: segments[1], Field: "cert"}
	if len(segments) == 3 {
		p.Key = segments[2]
	}
	text, err := m.Secrets.Value(p)
	if err != nil {
		t.Fatal(err)
	}
	return text
}

// A client is given the certificate it will meet: past a relay, which forwards
// bytes, and of a proxy, which ends the connection itself.
func TestUpstreamCertificate(t *testing.T) {
	l, m := certificateRoot(t, "{optional: true}")
	for _, issue := range validate.Check(CheckInput(l)) {
		t.Errorf("check: %s", issue.Message)
	}
	server, proxy := certificateOf(t, m, "server/tls/main"), certificateOf(t, m, "proxy/front")
	for client, want := range map[string]string{"direct": server, "relayed": server, "proxied": proxy, "plain": ""} {
		reaches, err := m.UpstreamsFor("node-1/"+client, l.Manifests["client"].Upstream)
		if err != nil || len(reaches) != 1 {
			t.Fatalf("%s: %v, %v", client, reaches, err)
		}
		if reaches[0].Certificate != want {
			t.Errorf("%s was given %q, want %q", client, reaches[0].Certificate, want)
		}
		context, err := json.Marshal(reaches)
		if err != nil || strings.Contains(string(context), "PRIVATE KEY") {
			t.Errorf("%s: the context holds a private key, or does not encode: %v", client, err)
		}
		rendered := renderOne(t, m, "node-1/"+client)
		if (rendered == "none") != (want == "") {
			t.Errorf("%s rendered %q", client, rendered)
		}
	}
}

func TestUpstreamCertificate_RequiredAndAbsent(t *testing.T) {
	l, m := certificateRoot(t, "{}")
	issues := validate.Check(CheckInput(l))
	const want = `instance "node-1/plain" needs the certificate of node-1/bare, which holds none`
	if len(issues) != 1 || issues[0].Message != want {
		t.Errorf("issues = %v, want %q alone", issues, want)
	}
	if _, err := m.RenderTarget("node-1/plain"); err == nil || !strings.Contains(err.Error(), "needs the certificate of node-1/bare") {
		t.Errorf("render = %v, want it refused", err)
	}
}

// A service that does not ask is given nothing, whatever its upstream holds.
func TestUpstreamCertificate_NotAskedFor(t *testing.T) {
	_, m := certificateRoot(t, "{}")
	reaches, err := m.UpstreamsFor("node-1/direct", nil)
	if err != nil || len(reaches) != 1 || reaches[0].Certificate != "" {
		t.Errorf("reaches = %v, %v; want no certificate", reaches, err)
	}
}

// What a person is handed pins the certificate their client meets, straight or
// through a relay.
func TestUpstreamCertificate_InAnExport(t *testing.T) {
	l, m := certificateRoot(t, "{optional: true}")
	pin := renderOne(t, m, "node-1/direct")
	if pin == "none" {
		t.Fatal("the instance dialling the server directly has no pin to compare with")
	}
	exports := 0
	for export := range l.Derived.ExportInstances() {
		exports++
		if got := renderOne(t, m, export.ID); got != pin {
			t.Errorf("%s pins %q, want %q", export.ID, got, pin)
		}
	}
	if exports != 2 {
		t.Errorf("%d exports, want one for each route", exports)
	}
}
