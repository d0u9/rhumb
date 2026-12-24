package engine

import (
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/privilege"
	"github.com/d0u9/rhumb/internal/runmode"
)

func checkManifestContract(t *testing.T, data []byte, want bundle.Manifest) {
	t.Helper()
	got, err := bundle.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("written manifest = %#v, want %#v", got, want)
	}
}

func TestManifestContract_RenderAll(t *testing.T) {
	for _, runtime := range []string{"host", "docker"} {
		t.Run(runtime, func(t *testing.T) {
			m := treeRoot(t, treeContainer)
			if err := os.WriteFile(filepath.Join(m.RootPath, "services/app/bundle/setup.sh"), []byte("echo setup\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			node := "id: srv\nhost: host-a\ndirs: {container: /srv/docker}\nplatform: linux/amd64\nservice_manager: systemd\ndownload: install\nruntime: " + runtime + "\n"
			if runtime == "docker" {
				node += "containers: [{name: example-net, subnet: 10.0.0.0/24, gateway: 10.0.0.1}]\naccounts: {alice: {uid: 1001, gid: 1002, group: example}}\n"
			}
			node += "instances:\n  - id: app-01\n    service: app\n    ports: {web: {port: 8443, published: web.example.com}}\n"
			if runtime == "docker" {
				node += "    containers: {example-net: 10.0.0.2}\n    deploy: {start: manual, stop_timeout: 2m}\n"
				deployment := "ports: {web: tcp}\nrestart: on-failure\nstop_timeout: 30s\n" + treeContainer + `  environment: {EXAMPLE: value}
  privileges: {read_only: true}
  restart_on: [conf/app.json]
  check: [example, check]
  setup: setup.sh
  volumes: [{source: /srv/example-data, target: /data, ro: true, propagation: rslave}]
  state: {cache: {target: /cache, named: true}, store: /store}
`
				deployment = strings.Replace(deployment, "defaults: {image: example:1}", "defaults: {image: 'example:1', account: alice, dns: [192.0.2.53]}", 1)
				if err := os.WriteFile(filepath.Join(m.RootPath, "services/app/deploy.yaml"), []byte(deployment), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if runtime == "host" {
				node += "    deploy: {dir: /opt/example}\n"
			}
			if err := os.WriteFile(filepath.Join(m.RootPath, "nodes/srv.yaml"), []byte(node), 0o600); err != nil {
				t.Fatal(err)
			}
			l, err := Load(m.RootPath)
			if err != nil {
				t.Fatal(err)
			}
			if len(l.Problems) != 0 {
				t.Fatalf("invalid test service: %v", l.Problems)
			}
			m.Data = l
			files, err := m.RenderAll([]string{"srv/app-01"})
			if err != nil {
				t.Fatal(err)
			}
			want := bundle.Manifest{
				Schema: 1, Node: "srv", Instance: "app-01", Service: "app", Runtime: runtime, Platform: "linux/amd64", ServiceManager: "systemd", Download: "install",
				Ports: []bundle.Port{{Name: "web", Port: 8443, Bind: []string{"203.0.113.10"}, Published: "web.example.com"}},
				Files: []bundle.File{
					{Path: "app.env"}, {Path: "conf/app.json"}, {Path: "conf/logo.png"}, {Path: "conf/more.env"}, {Path: "conf/raw.json"}, {Path: "input.json"}, {Path: "setup.sh", Executable: true}, {Path: "tools/helper", Executable: true}, {Path: "tools/run.sh", Executable: true},
				},
			}
			if runtime == "host" {
				want.Dir = "/opt/example"
			} else {
				want.Ports[0].Transport = "tcp"
				want.Mode = runmode.Mode{Start: "manual", Restart: "on-failure", StopTimeout: "2m"}
				want.Networks = []bundle.Network{{Name: "example-net", Subnet: "10.0.0.0/24", Gateway: "10.0.0.1", Address: "10.0.0.2"}}
				want.Accounts = map[string]bundle.Account{"alice": {UID: 1001, GID: 1002, Group: "example"}}
				for i := range want.Files {
					f := &want.Files[i]
					f.Place, f.Mode = f.Path, "0644"
					if f.Path != "input.json" && f.Path != "setup.sh" && f.Path != "app.env" {
						f.Place = path.Join(bundle.RuntimeDir, f.Path)
					}
					if f.Executable {
						f.Mode = "0700"
						if f.Path == "setup.sh" {
							f.Mode = "0755"
						}
					}
					if f.Path == "input.json" {
						f.Mode = "0600"
					}
				}
				want.Container = &bundle.Container{
					Dir: "/srv/docker/app", Name: "app-01", Hostname: "app-01", Image: "example:1",
					User: "1001:1002", DNS: []string{"192.0.2.53"},
					Environment: map[string]string{"EXAMPLE": "value"}, Privileges: &privilege.Container{ReadOnly: true},
					RestartOn: []string{"conf/app.json"}, Check: []string{"example", "check"}, Setup: "setup.sh",
					Volumes: map[string]string{"cache": "/cache"},
					Mounts: []bundle.Mount{
						{Source: "/srv/docker/app/mnt/conf", Target: "/etc/app", ReadOnly: true, Create: true},
						{Source: "/srv/docker/app/mnt/tools", Target: "/opt/tools", ReadOnly: true, Create: true, Mode: "0700", Owner: "1000:1000"},
						{Source: "/srv/docker/app/mnt/store", Target: "/store", Create: true, State: true},
						{Source: "/srv/example-data", Target: "/data", ReadOnly: true, Propagation: "rslave"},
					},
				}
			}
			count := 0
			for _, f := range files {
				if filepath.Base(f.Path) == bundle.ManifestFile {
					count++
					checkManifestContract(t, f.Bytes, want)
				}
			}
			if count != 1 {
				t.Fatalf("got %d manifests, want 1", count)
			}
		})
	}
}

// An instance's networks reach the manifest with the network's own range, and
// its unentered port no host mapping. A service writing its own compose file
// would leave the membership out, and is refused.
func TestManifestMembership(t *testing.T) {
	render := func(docker string) ([]File, error) {
		m := treeRoot(t, docker)
		for name, body := range map[string]string{
			"networks.yaml":  "networks: [{name: internet}, {name: home, subnet: 10.1.0.5/24, gateway: 10.1.0.1}]\nuniversal: internet\n",
			"nodes/srv.yaml": "id: srv\nhost: host-a\ndirs: {container: /srv/docker}\nruntime: docker\ncontainers: [{name: apps, subnet: 172.29.0.0/24}]\nuplinks: {home: lan0}\ninstances:\n  - id: app-01\n    service: app\n    ports: {web: 8443}\n    networks: {home: {ip: 10.1.0.21, mac: 02-00-00-00-00-AA, ipv6: true}}\n",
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
		return m.RenderAll([]string{"srv/app-01"})
	}
	if _, err := render("container: {compose: input.json}\n"); err == nil || !strings.Contains(err.Error(), "its own compose file") {
		t.Fatalf("own compose file: err = %v", err)
	}
	files, err := render(treeContainer + "\nports: {web: tcp}\n")
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(files, func(f File) bool { return path.Base(f.Path) == bundle.ManifestFile })
	got, err := bundle.Parse(files[i].Bytes)
	if err != nil {
		t.Fatal(err)
	}
	want := []bundle.Membership{{Network: "home", Subnet: "10.1.0.0/24", Gateway: "10.1.0.1", Parent: "lan0", IP: "10.1.0.21", MAC: "02:00:00:00:00:aa", IPv6: true}}
	if !reflect.DeepEqual(got.Memberships, want) || len(got.Ports) != 1 || len(got.Ports[0].Bind) != 0 {
		t.Fatalf("memberships %+v, ports %+v", got.Memberships, got.Ports)
	}
}
