package engine

import (
	"testing"

	"github.com/d0u9/rhumb/target"
	"github.com/d0u9/rhumb/validate"
)

func TestSharedIngressInventory(t *testing.T) {
	root := t.TempDir()
	for file, src := range map[string]string{
		"networks.yaml": "networks: [{name: internet}]\nuniversal: internet\n",
		"hosts.yaml": `hosts:
  host-a: {endpoints: {internet: {address: 192.0.2.1}}}
  host-b: {endpoints: {internet: {address: 192.0.2.2}}}
`,
		"users.yaml": "users: {}\n",
		"routes.yaml": `routes:
  site: {hops: [a/front:in, a/app:web]}
  extra: {hops: [a/front:in, a/extra:web]}
`,
		"nodes/a.yaml": `id: a
host: host-a
processes: {bundle: {service: site}}
instances:
  - {id: front, service: gateway, active_ingress: b/other, ports: {in: 443}}
  - id: app
    process: bundle
    service: site
    ports: {web: {port: 8010, published: app.example.com}}
  - id: extra
    service: site
    ports: {web: {port: 8011, published: extra.example.com}}
`,
		"nodes/b.yaml": `id: b
host: host-b
instances:
  - {id: other, service: gateway, ingress_source: a/front, ports: {in: 443}}
  - {id: local, service: site, backend_for: a/app, ports: {web: 9000}}
`,
		"services/gateway/confgen.yaml":        "auth: none\ndownstreams: many\ntemplate: templates/site.tmpl\ndefaults: document\noutput: sites.txt\n",
		"services/gateway/templates/site.tmpl": "{{range downstreams}}{{.Published}} {{if .Missing}}unavailable{{else}}{{.Address}}{{end}}{{end}}",
		"services/gateway/defaults.yaml":       "{}\n",
		"services/site/confgen.yaml":           "auth: none\ntemplate: templates/site.tmpl\ndefaults: document\noutput: site.txt\n",
		"services/site/templates/site.tmpl":    "example\n",
		"services/site/defaults.yaml":          "{}\n",
	} {
		writeOriginFile(t, root, file, src)
	}
	l, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if issues := validate.Check(CheckInput(l)); len(issues) > 0 {
		t.Fatal(issues)
	}
	targets := target.List(l.Resolved, l.Derived)
	for route, count := range map[string]int{"site": 2, "extra": 1} {
		matched, err := target.Match("node:b route:"+route, targets)
		if err != nil || len(matched) != count {
			t.Fatalf("%s: %v %v", route, matched, err)
		}
	}
	r := Renderer{Data: l}
	sites := r.downstreamsFor("b/other", true)
	if len(sites) != 2 || sites[0].Published != "extra.example.com" || !sites[0].Missing() || sites[0].Address != "" || sites[1].Published != "app.example.com" || sites[1].Instance != "local" || sites[1].Number != 9000 {
		t.Fatal(sites)
	}
}
