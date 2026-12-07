package testfixture

import (
	"path/filepath"
	"testing"
)

// RouterRoot writes one container network with a router and a listener.
func RouterRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range map[string]string{
		"networks.yaml": "networks: [{name: internet}]\nuniversal: internet\n",
		"hosts.yaml":    "hosts: {host-a: {endpoints: {internet: {address: 203.0.113.10}}}}\n",
		"nodes/node-a.yaml": `id: node-a
host: host-a
runtime: docker
containers:
  - {name: edge, subnet: 10.0.5.0/24, gateway: 10.0.5.1, router: router-01}
  - {name: other, subnet: 10.0.6.0/24}
instances:
  - id: router-01
    service: example
    containers: {edge: 10.0.5.10}
  - id: listener
    service: example
    ports: {main: 9000}
`,
		"services/example/confgen.yaml": "auth: none\ndefaults: document\ntemplate: config.tmpl\noutput: config.json\n",
		"services/example/config.tmpl":  "{{ toJSON (node).containers }}\n",
	} {
		WriteFile(t, filepath.Join(root, name), content)
	}
	return root
}
