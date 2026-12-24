package engine

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func invalidDNSRenderer(t *testing.T, template string) Renderer {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"networks.yaml":                   "networks: [{name: home}]\nuniversal: home\n",
		"hosts.yaml":                      "hosts:\n  host-a:\n    endpoints:\n      home: {address: origin.example.net}\n",
		"nodes/node-a.yaml":               "id: node-a\nhost: host-a\ndirs: {container: /srv/docker}\ninstances:\n  - id: resolver\n    service: dns\n    runtime: docker\n    ports:\n      main: {port: 53, published: service.example.test}\n",
		"services/dns/confgen.yaml":       "auth: none\ndefaults: document\ntemplate: templates/dns.tmpl\noutput: dns.txt\n",
		"services/dns/templates/dns.tmpl": template,
		"services/dns/deploy.yaml":        "ports: {main: udp}\ncontainer:\n  defaults: {image: example:1}\n  environment: {EXAMPLE: " + strconv.Quote(template) + "}\n",
		"names.yaml":                      "names: {service.example.test: missing.example.test}\n",
	}
	for path, content := range files {
		path = filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	loaded, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return Renderer{Data: loaded, RootPath: root}
}

// testDNSDeployment renders the instance's manifest alone, which holds what
// deploy.yaml's expressions became.
func testDNSDeployment(t *testing.T, r Renderer) (string, error) {
	t.Helper()
	const instance = "node-a/resolver"
	ref, err := r.findTarget(instance)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := r.manifestFor(instance, ref, nil)
	if err != nil {
		return "", err
	}
	data, err := encodeManifest(instance, manifest)
	return string(data), err
}

func TestDNSInvalidGraphStopsInstanceAndDeployRendering(t *testing.T) {
	for _, function := range []string{"names", "flatnames"} {
		t.Run(function, func(t *testing.T) {
			renderer := invalidDNSRenderer(t, "prefix {{range "+function+" \"home\"}}{{.Name}} {{.Type}} {{.Value}}{{end}}")
			files, err := renderer.RenderTarget("node-a/resolver")
			if err == nil || !strings.Contains(err.Error(), "duplicate") || len(files) != 0 {
				t.Fatalf("instance files=%v error=%v", files, err)
			}
			deploy, err := testDNSDeployment(t, renderer)
			if err == nil || !strings.Contains(err.Error(), "duplicate") || len(deploy) != 0 {
				t.Fatalf("deploy files=%v error=%v", deploy, err)
			}
		})
	}
}

func TestDNSInvalidGraphDoesNotStopUnrelatedRendering(t *testing.T) {
	renderer := invalidDNSRenderer(t, "ordinary configuration")
	files, err := renderer.RenderTarget("node-a/resolver")
	if err != nil || len(files) != 1 || string(files[0].Bytes) != "ordinary configuration" {
		t.Fatalf("instance files=%v error=%v", files, err)
	}
	deploy, err := testDNSDeployment(t, renderer)
	if err != nil || !strings.Contains(deploy, "EXAMPLE: ordinary configuration") {
		t.Fatalf("deploy files=%v error=%v", deploy, err)
	}
}

func TestDNSInvalidGraphStopsProcessRendering(t *testing.T) {
	renderer := invalidDNSRenderer(t, `{{range names "home"}}{{.Name}}{{end}}`)
	path := filepath.Join(renderer.RootPath, "nodes", "node-a.yaml")
	node, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := strings.Replace(string(node), "instances:", "processes:\n  dns-process: {service: dns}\ninstances:", 1)
	content = strings.Replace(content, "    runtime: docker", "    process: dns-process\n    runtime: docker", 1)
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	renderer.Data, err = Load(renderer.RootPath)
	if err != nil {
		t.Fatal(err)
	}
	files, err := renderer.RenderTarget("node-a/dns-process")
	if err == nil || !strings.Contains(err.Error(), "duplicate") || len(files) != 0 {
		t.Fatalf("process files=%v error=%v", files, err)
	}
}

func TestDNSBrokenAuthoredFileStopsNamesRendering(t *testing.T) {
	renderer := invalidDNSRenderer(t, `{{range names "home"}}{{.Name}}{{end}}`)
	if err := os.WriteFile(filepath.Join(renderer.RootPath, "names.yaml"), []byte("names: ["), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(renderer.RootPath); !errors.As(err, new(Unreadable)) {
		t.Fatalf("Load = %v, want Unreadable: a broken names file stops the root before rendering", err)
	}
}

func TestFlatnamesErrorIsLocalToRequestedNetwork(t *testing.T) {
	renderer := invalidDNSRenderer(t, "")
	root := renderer.RootPath
	writeOriginFile(t, root, "names.yaml", "names: {}\n")
	writeOriginFile(t, root, "networks.yaml", "networks: [{name: home}, {name: lab}]\nuniversal: home\n")
	writeOriginFile(t, root, "hosts.yaml", `hosts:
  host-a:
    endpoints:
      home: {address: origin.example.net}
      lab: {address: 192.0.2.10}
`)
	var err error
	renderer.Data, err = Load(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ function, network, want, diagnostic string }{
		{"flatnames", "home", "", `flatnames "home": node-a/resolver:main: cannot flatten external CNAME target "origin.example.net" without a DNS lookup`},
		{"names", "home", "CNAME origin.example.net", ""},
		{"flatnames", "lab", "A 192.0.2.10", ""},
	} {
		t.Run(tc.function+"/"+tc.network, func(t *testing.T) {
			template := `{{ range ` + tc.function + ` "` + tc.network + `" }}{{ .Type }} {{ .Value }}{{ end }}`
			writeOriginFile(t, root, "services/dns/templates/dns.tmpl", template)
			reload(t, &renderer)
			files, err := renderer.RenderTarget("node-a/resolver")
			if tc.diagnostic != "" {
				if err == nil || !strings.HasSuffix(err.Error(), tc.diagnostic) || len(files) != 0 {
					t.Fatalf("files=%v error=%v, want %s", files, err, tc.diagnostic)
				}
				return
			}
			if err != nil || len(files) != 1 || string(files[0].Bytes) != tc.want {
				t.Fatalf("files=%v error=%v, want %q", files, err, tc.want)
			}
		})
	}
}

func TestDNSMissingHostStopsDirectRender(t *testing.T) {
	r := invalidDNSRenderer(t, `records: {{names "home"}}`)
	if err := os.Remove(filepath.Join(r.RootPath, "names.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.RootPath, "hosts.yaml"), []byte("hosts: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var err error
	r.Data, err = Load(r.RootPath)
	if err != nil {
		t.Fatal(err)
	}
	files, err := r.RenderTarget("node-a/resolver")
	if err == nil || !strings.Contains(err.Error(), `host "host-a" does not exist`) || len(files) != 0 {
		t.Fatalf("files=%v err=%v", files, err)
	}
}
