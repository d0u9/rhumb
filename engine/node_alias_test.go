package engine_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/internal/testfixture"
)

func TestNodeAliasInTemplates(t *testing.T) {
	const instanceName = `{{ required (node).alias "node.alias" }}-{{ (instance).id }}`
	for _, tc := range []struct {
		name, host, template, want, wantError string
	}{
		{"uses host alias", "alias: edge-a, zone: dev, ", instanceName, "edge-a-listener", ""},
		{"requires alias", "", instanceName, "", "required: node.alias is missing"},
		{"id works without alias", "", "{{ (node).id }}", "node-a", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := testfixture.RouterRoot(t)
			testfixture.WriteFile(t, filepath.Join(root, "naming.yaml"), "domain: example.test\nzones: {dev: {}}\n")
			testfixture.WriteFile(t, filepath.Join(root, "hosts.yaml"), "hosts: {host-a: {"+tc.host+"endpoints: {internet: {address: 203.0.113.10}}}}\n")
			testfixture.WriteFile(t, filepath.Join(root, "services/example/config.tmpl"), tc.template)
			loaded, err := engine.Load(root)
			if err != nil {
				t.Fatal(err)
			}
			r := engine.Renderer{Data: loaded, RootPath: root}
			files, err := r.RenderTarget("node-a/listener")
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("render error = %v, want %q", err, tc.wantError)
				}
				return
			}
			if err != nil || len(files) != 1 || string(files[0].Bytes) != tc.want {
				t.Fatalf("rendered %v, err = %v, want %q", files, err, tc.want)
			}
		})
	}
}
