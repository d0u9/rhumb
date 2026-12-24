package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/diag"
	"github.com/d0u9/rhumb/resolve"
)

func TestProvidedValueFollowsInstanceRename(t *testing.T) {
	root := treeRoot(t, treeContainer).RootPath
	write := func(file, body string) {
		path := filepath.Join(root, file)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("services/app/confgen.yaml", "auth: none\ndefaults: document\nfiles: [{tree: bundle}]\nprovides:\n  hostname: '{{ (node).id }}-{{ (instance).id }}'\n")
	write("services/app/deploy.yaml", "container:\n  defaults: {image: example:1}\n  environment: {DEVICE: '{{ (instance).provides.hostname }}'}\n")
	write("services/client/confgen.yaml", "auth: none\ndefaults: document\nfiles: [{tree: bundle}]\n")
	write("services/client/defaults.yaml", "{}\n")

	write("services/client/bundle/device.txt.tmpl", "{{ (upstream).Values.hostname }}")
	write("nodes/client.yaml", "id: client\nhost: host-b\ninstances:\n  - id: consumer\n    service: client\n    upstream: {instance: srv/app-01, values: [hostname]}\n")
	write("hosts.yaml", "hosts: {host-a: {endpoints: {internet: {address: 203.0.113.10}}}, host-b: {endpoints: {internet: {address: 203.0.113.11}}}}\n")
	l, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	check := func(l Loaded, provider, want string) {
		t.Helper()
		m := Renderer{Data: l, RootPath: root}
		files, err := m.RenderTarget("client/consumer")
		if err != nil || len(files) != 1 || strings.TrimSpace(string(files[0].Bytes)) != want {
			t.Fatalf("consumer: %v, %v", files, err)
		}
		p, n, _ := l.Resolved.Program(provider, resolve.SkipBroken)
		var man bundle.Manifest
		if err := m.containerFor(provider, *p, n, *l.Deployments[p.Service].Container, &man); err != nil {
			t.Fatal(err)
		}
		if man.Container.Environment["DEVICE"] != want {
			t.Fatalf("provider: %v", man.Container.Environment)
		}
	}
	check(l, "srv/app-01", "srv-app-01")
	inv := l.Inv.Clone()
	changes := resolve.Rename(inv, resolve.TargetInstance, map[string]string{"srv/app-01": "node-a/exit"})
	if len(changes) != 1 || changes[0].File == "" || changes[0].New != "node-a/exit" {
		t.Fatalf("rename: %v", changes)
	}
	write("nodes/client.yaml", "id: client\nhost: host-b\ninstances:\n  - id: consumer\n    service: client\n    upstream: {instance: "+changes[0].New+", values: [hostname]}\n")
	if err := os.Remove(filepath.Join(root, "nodes/srv.yaml")); err != nil {
		t.Fatal(err)
	}
	write("nodes/node-a.yaml", "id: node-a\nhost: host-a\ndirs: {container: /srv/docker}\nruntime: docker\ninstances: [{id: exit, service: app}]\n")
	l, err = Load(root)
	if err != nil {
		t.Fatal(err)
	}
	check(l, "node-a/exit", "node-a-exit")
	write("nodes/node-a.yaml", "id: node-a\nhost: host-a\ndirs: {container: /srv/docker}\n")
	l, err = Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := RefuseInvalid(l); err == nil || !strings.Contains(err.Error(), "upstream instance \"node-a/exit\" does not exist") {
		t.Fatalf("check: %v", err)
	}
}

func TestProvidedValueRejectsMissingTemplateMapKey(t *testing.T) {
	m := treeRoot(t, treeContainer)
	p, n, _ := m.Data.Resolved.Program("srv/app-01", resolve.SkipBroken)
	for _, expr := range []string{"{{ (node).alias }}", `{{ index (node) "missing" }}`} {
		if _, err := m.providedValues(*p, n, map[string]string{"hostname": expr}); err == nil {
			t.Errorf("accepted missing key in %s", expr)
		}
	}
}

func TestProcessValueUpstream(t *testing.T) {
	root := treeRoot(t, treeContainer).RootPath
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, path), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("hosts.yaml", "hosts: {host-a: {endpoints: {internet: {address: 203.0.113.10}}}, host-b: {endpoints: {internet: {address: 203.0.113.11}}}}\n")
	write("services/app/confgen.yaml", "auth: none\ndefaults: document\ntemplate: config.tmpl\noutput: config.txt\nprovides: {hostname: '{{ (node).id }}', empty: ''}\n")
	write("services/app/config.tmpl", "{{ with upstream }}{{ .Values.hostname }}{{ end }}")
	for _, tc := range []struct{ target, key, wantError string }{
		{"srv/app-01", "hostname", ""},
		{"srv/missing", "hostname", "upstream instance \"srv/missing\" does not exist"},
		{"srv/app-01", "unknown", "does not provide \"unknown\""},
		{"srv/app-01", "empty", "provides an empty \"empty\""},
	} {
		write("nodes/client.yaml", "id: client\nhost: host-b\nruntime: docker\nprocesses:\n  consumer: {service: app, upstream: {instance: "+tc.target+", values: ["+tc.key+"]}}\ninstances: [{id: member, service: app, process: consumer}]\n")
		loaded, err := Load(root)
		if err != nil {
			t.Fatal(err)
		}
		if tc.wantError != "" {
			err = RefuseInvalid(loaded)
			if err == nil || !strings.Contains(err.Error(), "client/consumer.upstream:") || !strings.Contains(err.Error(), tc.wantError) {
				t.Errorf("check: %v, want %s", err, tc.wantError)
			}
			continue
		}
		m := Renderer{Data: loaded, RootPath: root}
		files, err := m.RenderTarget("client/consumer")
		if err != nil || len(files) != 1 || string(files[0].Bytes) != "srv" {
			t.Fatalf("process render: %v, %v", files, err)
		}
	}
}

func TestFailedProviderIsReportedOnce(t *testing.T) {
	root := treeRoot(t, treeContainer).RootPath
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, path), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("hosts.yaml", "hosts: {host-a: {endpoints: {internet: {address: 203.0.113.10}}}, host-b: {endpoints: {internet: {address: 203.0.113.11}}}}\n")
	write("services/app/confgen.yaml", "auth: none\ndefaults: document\ntemplate: config.tmpl\noutput: config.txt\nprovides: {hostname: '{{ (node).missing }}'}\n")
	write("services/app/config.tmpl", "x")
	write("nodes/client.yaml", "id: client\nhost: host-b\nruntime: docker\nprocesses:\n  consumer: {service: app, upstream: {instance: srv/app-01, values: [hostname]}}\ninstances: [{id: member, service: app, process: consumer}]\n")
	loaded, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range loaded.Problems {
		if strings.Contains(p.Message, "client/consumer.upstream") {
			t.Errorf("reader of a failed provider reported again: %s", p.Message)
		}
	}
	if !slices.ContainsFunc(loaded.Problems, func(p diag.Problem) bool { return strings.Contains(p.Message, `srv/app-01 provides "hostname"`) }) {
		t.Errorf("provider failure not reported: %v", loaded.Problems)
	}
}

func TestUpstreamOfServiceProvidingNothing(t *testing.T) {
	root := treeRoot(t, treeContainer).RootPath
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, path), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("hosts.yaml", "hosts: {host-a: {endpoints: {internet: {address: 203.0.113.10}}}, host-b: {endpoints: {internet: {address: 203.0.113.11}}}}\n")
	write("services/app/confgen.yaml", "auth: none\ndefaults: document\ntemplate: config.tmpl\noutput: config.txt\n")
	write("services/app/config.tmpl", "x")
	write("nodes/client.yaml", "id: client\nhost: host-b\nruntime: docker\nprocesses:\n  consumer: {service: app, upstream: {instance: srv/app-01, values: [hostname]}}\ninstances: [{id: member, service: app, process: consumer}]\n")
	loaded, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := RefuseInvalid(loaded); err == nil || !strings.Contains(err.Error(), `does not provide "hostname"`) {
		t.Fatalf("check: %v", err)
	}
}
