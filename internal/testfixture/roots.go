package testfixture

import (
	"os"
	"path/filepath"
	"testing"

	yaml "gopkg.in/yaml.v3"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

func WriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func BuildInspectRoot(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	WriteFile(t, filepath.Join(dir, "services", "ssserver", "confgen.yaml"), `
secret:
  kind: base64
  bytes: 32
template: templates/config.json.tmpl
defaults: element
output: config.json
auth: per-principal
self:
  psk: {set: true}
`)
	WriteFile(t, filepath.Join(dir, "services", "ssserver", "templates", "config.json.tmpl"), "{}\n")
	WriteFile(t, filepath.Join(dir, "services", "ssserver", "exports", "ss-json", "templates", "config.json.tmpl"), "{}\n")
	WriteFile(t, filepath.Join(dir, "services", "ssserver", "exports", "ss-json", "confgen.yaml"), `
template: templates/config.json.tmpl
defaults: element
output: config.json
`)
	WriteFile(t, filepath.Join(dir, "nodes", "srv.yaml"), `
id: srv
host: host-a
instances:
  - id: ss-srv
    service: ssserver
    ports:
      main: {port: 38250, self: [psk.main]}
      alt: {port: 49217, self: [psk.alt]}
`)
	WriteFile(t, filepath.Join(dir, "nodes", "laptop.yaml"), `
id: laptop
host: host-b
owner: dana
`)
	WriteFile(t, filepath.Join(dir, "nodes", "bad.yaml"), "id: [unterminated\n")
	WriteFile(t, filepath.Join(dir, "users.yaml"), `
users:
  dana:
    access: [sea]
  yak:
    devices: none
    access: [sea]
`)
	WriteFile(t, filepath.Join(dir, "routes.yaml"), `
routes:
  sea:
    hops: [srv/ss-srv:main]
`)
	WriteFile(t, filepath.Join(dir, "networks.yaml"), `
networks: [{name: internet}]
universal: internet
`)
	WriteTestHost(t, dir, "host-a", inventory.Host{Endpoints: map[string]inventory.Endpoint{"internet": {Address: "203.0.113.10"}}})
	WriteTestHost(t, dir, "host-b", inventory.Host{})
	return dir
}

func BuildRenderableRoot(t *testing.T) (root, secretsDir string) {
	t.Helper()
	root = t.TempDir()
	WriteFile(t, filepath.Join(root, "services", "hysteria2", "confgen.yaml"), `
template: templates/server.yaml.tmpl
defaults: document
output: config.yaml
auth: per-principal
`)
	WriteFile(t, filepath.Join(root, "services", "hysteria2", "templates", "server.yaml.tmpl"),
		"listen: {{ .listen }} on {{ (node).id }}\n")
	WriteFile(t, filepath.Join(root, "services", "hysteria2", "defaults.yaml"), "listen: :443\n")
	WriteFile(t, filepath.Join(root, "nodes", "srv.yaml"), `
id: srv
host: host-a
instances:
  - id: u-node-group-09
    service: hysteria2
    ports:
      main: 443
`)

	WriteTestHost(t, root, "host-a", inventory.Host{Endpoints: map[string]inventory.Endpoint{"internet": {Address: "203.0.113.10"}}})
	secretsDir = t.TempDir()
	return root, secretsDir
}

func BuildSharedRoot(t *testing.T) (root, secretsDir string) {
	t.Helper()
	root = t.TempDir()
	WriteFile(t, filepath.Join(root, "services", "ssserver", "confgen.yaml"), `
template: templates/server.json.tmpl
defaults: element
output: config.json
auth: per-principal
self:
  psk: {set: true}
`)
	WriteFile(t, filepath.Join(root, "services", "ssserver", "exports", "ss-json", "confgen.yaml"), `
template: templates/client.json.tmpl
defaults: element
output: config.json
upstream:
  shared: {}
`)
	WriteFile(t, filepath.Join(root, "services", "ssserver", "templates", "server.json.tmpl"), "{}\n")
	WriteFile(t, filepath.Join(root, "services", "ssserver", "defaults.yaml"), "{}\n")
	WriteFile(t, filepath.Join(root, "services", "ssserver", "exports", "ss-json", "templates", "client.json.tmpl"),
		"password: {{ join \":\" (upstream).Shared }}:{{ (upstream).Secret }}\n")
	WriteFile(t, filepath.Join(root, "services", "ssserver", "exports", "ss-json", "defaults.yaml"), "{}\n")
	WriteFile(t, filepath.Join(root, "nodes", "srv.yaml"), `
id: srv
host: host-a
instances:
  - id: ss-srv
    service: ssserver
    ports:
      main: {port: 38250, self: [psk.main]}
`)
	WriteFile(t, filepath.Join(root, "nodes", "laptop.yaml"), `
id: laptop
host: host-b
owner: dana
`)
	WriteFile(t, filepath.Join(root, "users.yaml"), `
users:
  dana:
    access: [sea]
`)
	WriteFile(t, filepath.Join(root, "routes.yaml"), `
routes:
  sea:
    hops: [srv/ss-srv:main]
`)
	WriteFile(t, filepath.Join(root, "networks.yaml"), `
networks: [{name: internet}]
universal: internet
`)

	WriteTestHost(t, root, "host-a", inventory.Host{Endpoints: map[string]inventory.Endpoint{"internet": {Address: "203.0.113.10"}}})
	WriteTestHost(t, root, "host-b", inventory.Host{})
	secretsDir = t.TempDir()
	WriteFile(t, filepath.Join(secretsDir, "srv/ss-srv", "main", "dana", "default"), "user-psk")
	return root, secretsDir
}

// WriteTestHost updates explicit host declarations without adapting node YAML.
func WriteTestHost(t *testing.T, root, id string, host inventory.Host) {
	t.Helper()
	path := filepath.Join(root, inventory.HostsFilename)
	doc := struct {
		Hosts map[string]inventory.Host `yaml:"hosts"`
	}{}
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err == nil {
		if err := yaml.Unmarshal(data, &doc); err != nil {
			t.Fatal(err)
		}
	}
	if doc.Hosts == nil {
		doc.Hosts = map[string]inventory.Host{}
	}
	doc.Hosts[id] = host
	data, err = yaml.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	WriteFile(t, path, string(data))
}

// BuildExportableRoot is BuildRenderableRoot plus a second, unmanaged-user
// target, so an export exercises both a node's directory and a bundle named
// for the person instead.
func BuildExportableRoot(t *testing.T) (root, secretsDir string) {
	t.Helper()
	root, secretsDir = BuildRenderableRoot(t)

	WriteFile(t, filepath.Join(root, "services", "hysteria2", "confgen.yaml"), `
template: templates/server.yaml.tmpl
defaults: document
output: config.yaml
auth: per-principal
`)
	WriteFile(t, filepath.Join(root, "services", "hysteria2", "exports", "link", "confgen.yaml"), `
template: templates/link.tmpl
defaults: element
output: share.txt
`)
	WriteFile(t, filepath.Join(root, "services", "hysteria2", "exports", "link", "templates", "link.tmpl"),
		"hysteria2://{{ (upstream).Address }}:{{ (upstream).Number }}\n")
	WriteFile(t, filepath.Join(root, "users.yaml"), `
users:
  friend-a:
    username: yak
    devices: none
    access: [sea]
`)
	WriteFile(t, filepath.Join(root, "routes.yaml"), `
routes:
  sea:
    hops: [srv/u-node-group-09:main]
`)
	WriteFile(t, filepath.Join(root, "networks.yaml"), `
networks: [{name: internet}]
universal: internet
`)

	inv, err := inventory.Load(root)
	if err != nil {
		t.Fatalf("inventory.Load: %v", err)
	}
	confRoot, err := confgen.Load(root)
	if err != nil {
		t.Fatalf("confgen.Load: %v", err)
	}
	manifests := map[string]confgen.Manifest{}
	for _, svc := range confRoot.Services {
		manifests[svc.Name] = svc.Manifest
	}
	graph := resolve.Resolve(inv)
	model, err := derive.Derive(graph, manifests)
	if err != nil {
		t.Fatalf("derive.Derive: %v", err)
	}
	implied := engine.ImpliedSecrets(model)
	if err := engine.GenerateSecrets(secretsDir, implied, graph, manifests); err != nil {
		t.Fatalf("secretstore.Generate: %v", err)
	}

	return root, secretsDir
}
