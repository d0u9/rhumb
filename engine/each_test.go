package engine_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/diag"
	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/internal/testfixture"
)

const eachInstance = "srv/app-01"

func eachRenderer(t *testing.T, values, tail, fixedTemplate string) engine.Renderer {
	t.Helper()
	root := t.TempDir()
	for path, body := range map[string]string{
		"services/app/confgen.yaml": "auth: none\ndefaults: document\nfiles:\n" +
			"  - {template: main.tmpl, output: app.conf}\n" +
			"  - {template: site.tmpl, each: sites, output: 'sites/{key}.conf'}\n" + tail +
			"  - {template: main.tmpl, output: last.conf}\n",
		"services/app/main.tmpl":     fixedTemplate,
		"services/app/site.tmpl":     `{{ (item).key }}={{ (item).value.listen }}|{{ $.setting }}|{{ $.sites.alpha.listen }}`,
		"services/app/defaults.yaml": "setting: default\nsites: {fallback: {listen: unused}}\n",
		"nodes/srv.yaml":             "id: srv\nhost: host-a\ninstances:\n  - id: app-01\n    service: app\n" + values,
		"networks.yaml":              "networks: [{name: internet}]\nuniversal: internet\n",
		"hosts.yaml":                 "hosts: {host-a: {endpoints: {internet: {address: 203.0.113.10}}}}\n",
	} {
		testfixture.WriteFile(t, filepath.Join(root, path), body)
	}
	loaded, err := engine.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return engine.Renderer{Data: loaded, RootPath: root}
}

func TestRenderEachKeepsOrderAndContext(t *testing.T) {
	r := eachRenderer(t, "    values: {setting: custom, sites: {beta: {listen: edge}, alpha: {listen: apps}}}\n", "", `{{ $.setting }}`)
	if len(r.Data.Problems) != 0 {
		t.Fatalf("load problems: %v", r.Data.Problems)
	}
	files, err := r.RenderTarget(eachInstance)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, file := range files {
		got = append(got, file.Output+":"+string(file.Bytes))
	}
	want := []string{"app.conf:custom", "sites/alpha.conf:alpha=apps|custom|apps", "sites/beta.conf:beta=edge|custom|apps", "last.conf:custom"}
	if !slices.Equal(got, want) {
		t.Fatalf("files = %v, want %v", got, want)
	}
}

func TestRenderEachSkipsEmptyOrMissingMapping(t *testing.T) {
	for _, values := range []string{"", "    values: {sites: {}}\n", "    values: {sites: null}\n"} {
		r := eachRenderer(t, values, "", "fixed")
		files, err := r.RenderTarget(eachInstance)
		if err != nil || len(files) != 2 || files[0].Output != "app.conf" || files[1].Output != "last.conf" {
			t.Fatalf("values %q: files = %v, err = %v", values, files, err)
		}
	}
}

func TestEachOutputProblemsReachCheckAndRender(t *testing.T) {
	for _, tc := range []struct{ name, sites, tail, want string }{
		{"not a mapping", "[alpha]", "", `values["sites"]: expected a mapping`},
		{"empty key", "{'': {}}", "", `key ""`},
		{"slash", "{'bad/key': {}}", "", `key "bad/key"`},
		{"dot", "{'.hidden': {}}", "", `key ".hidden"`},
		{"backslash", `{'bad\key': {}}`, "", "holds a backslash"},
		{"duplicate", "{alpha: {}}", "  - {template: main.tmpl, output: sites/alpha.conf}\n", `output "sites/alpha.conf" is written twice`},
		{"case folding", "{alpha: {}, Alpha: {}}", "", "differ only in case"},
		{"file and directory", "{alpha: {}}", "  - {template: main.tmpl, output: sites}\n", "needs it to be a directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := eachRenderer(t, "    values: {sites: "+tc.sites+"}\n", tc.tail, "fixed")
			// Load reports it against the node file holding the values.
			if p := r.Data.Problems; len(p) != 1 || p[0].Kind != diag.Output || p[0].File != "nodes/srv.yaml" || !strings.Contains(p[0].Message, tc.want) {
				t.Fatalf("load problems = %v, want one diag.Output of nodes/srv.yaml with %q", p, tc.want)
			}
			_, err := r.RenderTarget(eachInstance)
			if err == nil || !strings.Contains(err.Error(), eachInstance) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("render error = %v, want instance and %q", err, tc.want)
			}
			if err := engine.RefuseInvalid(r.Data); err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), eachInstance) {
				t.Fatalf("check error = %v, want instance and %q", err, tc.want)
			}
		})
	}
}

func TestItemRequiresEach(t *testing.T) {
	r := eachRenderer(t, "    values: {sites: {}}\n", "", "{{ item }}")
	_, err := r.RenderTarget(eachInstance)
	if err == nil || !strings.Contains(err.Error(), "item is available only in a file with each") {
		t.Fatalf("render error = %v", err)
	}
}

func TestCheckAndExportRefuseSharedOutputNames(t *testing.T) {
	for _, tc := range []struct{ name, files, values, deployOutput string }{
		{"fixed", "", "", "app.conf"},
		{"empty each", "  - {template: site.tmpl, each: sites, output: 'sites/{key}.conf'}\n", "", "app.conf"},
		{"expanded each", "  - {template: site.tmpl, each: sites, output: 'sites/{key}.conf'}\n", "    values: {sites: {alpha: {listen: apps}}}\n", "sites/alpha.conf"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := eachRenderer(t, "", "", "fixed").RootPath
			for path, body := range map[string]string{
				"services/app/confgen.yaml":        "auth: none\ndefaults: document\nfiles:\n  - {template: main.tmpl, output: app.conf}\n" + tc.files,
				"services/app/deploy/confgen.yaml": "defaults: document\nfiles: [{template: deploy.tmpl, output: " + tc.deployOutput + "}]\n",
				"services/app/deploy/deploy.tmpl":  "deploy\n",
				"nodes/srv.yaml":                   "id: srv\nhost: host-a\nruntime: docker\ninstances:\n  - id: app-01\n    service: app\n" + tc.values,
			} {
				testfixture.WriteFile(t, filepath.Join(root, path), body)
			}
			loaded, err := engine.Load(root)
			if err != nil {
				t.Fatal(err)
			}
			r := engine.Renderer{Data: loaded, RootPath: root}
			if _, err := r.RenderTarget(eachInstance); err != nil {
				t.Fatalf("configuration preview: %v", err)
			}
			_, exportErr := r.RenderAll([]string{eachInstance})
			want := eachInstance + ": output \"" + tc.deployOutput + "\" is written twice"
			for _, got := range []error{engine.RefuseInvalid(loaded), exportErr} {
				if got == nil || !strings.Contains(got.Error(), want) {
					t.Errorf("error = %v, want %q", got, want)
				}
			}
		})
	}
}

// A file docker.yaml places through an each pattern alone, which no
// instance renders, is reported: its key is likely misspelt.
func TestCheckReportsDockerNameNoInstanceRenders(t *testing.T) {
	root := eachRenderer(t, "    values: {sites: {alpha: {listen: apps}}}\n", "", "fixed").RootPath
	testfixture.WriteFile(t, filepath.Join(root, "services/app/docker.yaml"),
		"defaults: {image: example:1}\nfiles: {sites/alpha.conf: {mode: '0600'}, sites/alpah.conf: {mode: '0600'}}\n")
	loaded, err := engine.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	want := "services/app/docker.yaml: sites/alpah.conf matches an each output, but no instance renders it"
	if p := loaded.Problems; len(p) != 1 || p[0].Message != want {
		t.Fatalf("load problems = %v, want %q", p, want)
	}
}
