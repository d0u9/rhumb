package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/platform"
)

// What the inventory says of a container's network reaches the manifest, and its
// template reads where the program has to listen: at the gateway another container
// dials, and at every interface in a container with a network of its own.
func TestNetworkOf_RenderAll(t *testing.T) {
	for _, tc := range []struct{ name, network, listens string }{
		{"the node's", "network_of: node", "10.0.0.1"},
		{"its own", "containers: {apps: }", "0.0.0.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := treeRoot(t, "ports: {web: tcp}\n"+treeContainer)
			for name, body := range map[string]string{
				"services/app/bundle/listen.txt.tmpl": "{{ range listen \"web\" }}{{ . }} {{ end }}",
				"nodes/srv.yaml": `id: srv
host: host-a
platform: linux/amd64
runtime: docker
dirs: {container: /srv/docker}
containers: [{name: apps, subnet: 10.0.0.0/24, gateway: 10.0.0.1}]
instances:
  - {id: app-01, service: app, ` + tc.network + `, ports: {web: 8443}}
  - {id: app-02, service: app, ports: {web: 8444}, deploy: {dir: /srv/docker/other}, dials: {app: "app-01:web"}}
`,
			} {
				if err := os.WriteFile(filepath.Join(m.RootPath, name), []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			l, err := Load(m.RootPath)
			if err != nil || len(l.Problems) != 0 {
				t.Fatal(err, l.Problems)
			}
			m.Data = l
			caller, err := m.RenderAll([]string{"srv/app-02"})
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range caller {
				if filepath.Base(f.Path) != bundle.ManifestFile {
					continue
				}
				man, err := bundle.Parse(f.Bytes)
				if err != nil || (man.NodeGateway == "10.0.0.1") != (tc.listens == "10.0.0.1") {
					t.Errorf("the caller reaches its node at %q, %v", man.NodeGateway, err)
				}
			}
			files, err := m.RenderAll([]string{"srv/app-01"})
			if err != nil {
				t.Fatal(err)
			}
			seen := 0
			for _, f := range files {
				switch filepath.Base(f.Path) {
				case "listen.txt":
					seen++
					if got := strings.TrimSpace(string(f.Bytes)); got != tc.listens {
						t.Errorf("listens at %q, want %q", got, tc.listens)
					}
				case bundle.ManifestFile:
					seen++
					man, err := bundle.Parse(f.Bytes)
					if err != nil {
						t.Fatal(err)
					}
					apps := []bundle.Network{{Name: "apps", Subnet: "10.0.0.0/24", Gateway: "10.0.0.1"}}
					if tc.listens == "10.0.0.1" {
						if man.NetworkOf != platform.NodeNetwork || !slices.Equal(man.Gateways, apps) || man.Networks != nil || !slices.Equal(man.Ports[0].Bind, []string{"10.0.0.1"}) {
							t.Errorf("manifest = %+v", man)
						}
					} else if man.NetworkOf != "" || man.Gateways != nil || !slices.Equal(man.Networks, apps) || len(man.Ports[0].Bind) != 0 {
						t.Errorf("manifest = %+v", man)
					}
				}
			}
			if seen != 2 {
				t.Fatalf("found %d of the 2 files", seen)
			}
		})
	}
}
