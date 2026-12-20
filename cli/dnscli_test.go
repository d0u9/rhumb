package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/internal/testfixture"
)

func TestDNSJSONUsesAccessEndpoint(t *testing.T) {
	root := t.TempDir()
	testfixture.WriteFile(t, filepath.Join(root, "naming.yaml"), "domain: example.test\nzones: {private: {domain: vpn.example.test}}\n")
	testfixture.WriteFile(t, filepath.Join(root, "networks.yaml"), "networks: [{name: internet}, {name: home}]\nuniversal: internet\n")
	testfixture.WriteFile(t, filepath.Join(root, "hosts.yaml"), "hosts:\n  host-a:\n    endpoints:\n      internet: {address: origin.example.net}\n")
	testfixture.WriteFile(t, filepath.Join(root, "nodes", "node-1.yaml"), `id: node-1
host: host-a
instances:
  - id: web
    service: example
    ports:
      main: {port: 443, published: [web.example.test, files.example.test, device.vpn.example.test, web.notexample.test]}
`)
	testfixture.WriteFile(t, filepath.Join(root, "services", "example", "confgen.yaml"), "auth: none\ndefaults: document\ntemplate: example.tmpl\noutput: example.txt\n")
	testfixture.WriteFile(t, filepath.Join(root, "services", "example", "example.tmpl"), "example configuration\n")
	var out bytes.Buffer
	if err := Call(nil, &out, io.Discard, []string{"dns", "internet"}, nil, Settings{Root: root}); err != nil {
		t.Fatal(err)
	}
	var data struct {
		Network string           `json:"network"`
		Records []map[string]any `json:"records"`
	}
	if err := json.Unmarshal(out.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	if data.Network != "internet" || len(data.Records) != 4 {
		t.Fatal(data)
	}
	for _, r := range data.Records {
		expectedValue, expectedSource := "origin.example.net", "node-1/web:main"
		if len(r) != 4 || r["type"] != "CNAME" || r["value"] != expectedValue || r["source"] != expectedSource {
			t.Fatal(r)
		}
	}
	before := out.String()
	out.Reset()
	if err := Call(nil, &out, io.Discard, []string{"dns", "internet"}, Values{"domain": {"EXAMPLE.TEST."}}, Settings{Root: root}); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(out.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	if len(data.Records) != 2 || data.Records[0]["name"] != "files.example.test" || data.Records[1]["name"] != "web.example.test" {
		t.Fatalf("domain filter: %v", data.Records)
	}
	out.Reset()
	if err := Call(nil, &out, io.Discard, []string{"dns", "internet"}, Values{"domain": {""}}, Settings{Root: root}); err == nil || !strings.Contains(err.Error(), "invalid DNS domain") {
		t.Fatalf("an empty --domain was accepted: %v", err)
	}
	out.Reset()
	if err := Call(nil, &out, io.Discard, []string{"dns", "internet"}, nil, Settings{Root: root}); err != nil || out.String() != before {
		t.Fatal("nondeterministic JSON", err)
	}
	out.Reset()
	if err := Call(nil, &out, io.Discard, []string{"dns", "home"}, nil, Settings{Root: root}); err != nil || !strings.Contains(out.String(), `"records": []`) {
		t.Fatal("empty network", err, &out)
	}
	out.Reset()
	if err := Call(nil, &out, io.Discard, []string{"dns", "missing"}, nil, Settings{Root: root}); err == nil || out.Len() != 0 {
		t.Fatal("unknown network accepted")
	}
	testfixture.WriteFile(t, filepath.Join(root, "names.yaml"), "names: {web.example.test: files.example.test}\n")
	out.Reset()
	if err := Call(nil, &out, io.Discard, []string{"dns", "internet"}, nil, Settings{Root: root}); err == nil || out.Len() != 0 {
		t.Fatal("conflict emitted JSON")
	}
}

func TestOrdinaryDNSExportRejectsConflictsWithoutOutput(t *testing.T) {
	root := t.TempDir()
	testfixture.WriteFile(t, filepath.Join(root, "networks.yaml"), "networks: [{name: internet}]\nuniversal: internet\n")
	testfixture.WriteFile(t, filepath.Join(root, "hosts.yaml"), "hosts:\n  host-a:\n    endpoints:\n      internet: {address: origin.example.net}\n")
	testfixture.WriteFile(t, filepath.Join(root, "nodes", "node-1.yaml"), "id: node-1\nhost: host-a\ninstances:\n  - id: resolver\n    service: dns\n    ports:\n      main: {port: 53, published: service.example.test}\n")
	testfixture.WriteFile(t, filepath.Join(root, "services", "dns", "confgen.yaml"), "auth: none\ndefaults: document\ntemplate: dns.tmpl\noutput: dns.txt\n")
	testfixture.WriteFile(t, filepath.Join(root, "services", "dns", "dns.tmpl"), "partial {{range names \"internet\"}}{{.Name}} {{.Type}} {{.Value}}{{end}}")
	testfixture.WriteFile(t, filepath.Join(root, "names.yaml"), "names: {service.example.test: missing.example.test}\n")
	var out bytes.Buffer
	err := Call(nil, &out, io.Discard, []string{"export", "*"}, Values{"to": {"-"}, "yes": {"true"}}, Settings{Root: root})
	if err == nil || !strings.Contains(err.Error(), "duplicate") || out.Len() != 0 {
		t.Fatalf("invalid DNS exported: error=%v output=%q", err, out.String())
	}
}
