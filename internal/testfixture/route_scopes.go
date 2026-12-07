package testfixture

import (
	"path/filepath"
	"testing"
)

const ScopedRoutes = `routes:
  lan:
    site:
      hops: [node-a/proxy-01:https, node-a/site-01:web]
      name: site.example.test
      also: [edge, node-a]
    home:
      hops: [node-a/proxy-01:https]
      name: home.example.test
      also: [edge]
`

func RouteScopesRoot(t *testing.T, routes, proxyOptions string) string {
	t.Helper()
	root := t.TempDir()
	for name, body := range map[string]string{
		"networks.yaml": "networks: [{name: internet}, {name: lan, subnet: 192.0.2.0/24}, {name: spare, subnet: 198.51.100.0/24}]\nuniversal: internet\n",
		"hosts.yaml":    "hosts: {host-a: {endpoints: {internet: {address: 203.0.113.10}, lan: {address: 192.0.2.10}}}}\n",
		"routes.yaml":   routes,
		"nodes/node-a.yaml": `id: node-a
host: host-a
runtime: docker
containers: [{name: edge, subnet: 10.0.5.0/24}]
instances:
  - id: proxy-01
    service: example-proxy
    containers: {edge: 10.0.5.10}
    ports:
      https: {port: 443, published: [site.example.test, home.example.test, unused.example.test]}
  - id: site-01
    service: example-site
    ports:
      web: {port: 8080` + proxyOptions + "}\n",
		"services/example-proxy/confgen.yaml": "auth: none\ndownstreams: many\ndefaults: document\ntemplate: config.tmpl\noutput: config.txt\n",
		"services/example-proxy/config.tmpl": `{{ range downstreams }}{{ .Published }}={{ toJSON .Scopes }}
{{ end }}{{ toJSON (instance).published }}
{{ range flatnames "edge" }}{{ .Name }}={{ .Value }}
{{ end }}`,
		"services/example-site/confgen.yaml": "auth: none\ndefaults: document\ntemplate: site.tmpl\noutput: site.txt\n",
		"services/example-site/site.tmpl":    "site\n",
	} {
		WriteFile(t, filepath.Join(root, name), body)
	}
	return root
}
