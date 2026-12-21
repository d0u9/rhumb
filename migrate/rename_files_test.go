package migrate

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/d0u9/rhumb/internal/testfixture"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

// renameRoot writes every reference kind migrate renames at least once.
func renameRoot(t *testing.T) string {
	root := t.TempDir()
	files := map[string]string{
		"networks.yaml": "networks:\n  - {name: net-1, subnet: 10.0.0.0/24}\nuniversal: net-1\n",
		"naming.yaml":   "domain: example.net\nzones: {dev: {}, lab: {}}\ndevice_zone: dev\ncontainer_zone: dev\n",
		"hosts.yaml": `hosts:
  host-a:
    alias: host-a
    zone: dev
    reaches: [net-1]
    endpoints:
      net-1: {address: 192.0.2.1}
    interfaces:
      eth0:
        addresses:
          main: {network: net-1, ip: 10.0.0.2}
devices:
  switch-1:
    interfaces:
      eth0:
        addresses:
          main: {network: net-1, ip: 10.0.0.3}
`,
		"users.yaml": `sets:
  s1: [r1]
users:
  alice:
    access: [r1]
    credentials:
      default: {access: [r1], reaches: [net-1]}
`,
		"routes.yaml": "routes:\n  r1:\n    hops: [node-a/app:main]\n    also: [net-1]\n    name: app.example.net\n",
		"links.yaml":  "links:\n  l1: {from: node-a/app, to: node-a/app:main}\n",
		"nodes/node-a.yaml": `id: node-a
host: host-a
artifacts:
  tools:
    exports:
      token.json: {user: alice, export: notify}
containers:
  - {name: edge, subnet: 10.0.5.0/24, router: app}
uplinks: {net-1: lan0}
profiles:
  p1: {access: [r1]}
processes:
  proc-1: {service: svc, upstream: {instance: node-a/app, values: [hostname]}}
instances:
  - id: app
    service: svc
    active_ingress: node-a/app
    ingress_source: node-a/app
    backend_for: node-a/app
    containers: {edge: ""}
    networks: {net-1: {ip: 10.0.0.4, mac: "02:00:00:00:00:04"}}
    process: proc-1
    ports: {main: 1}
    dials: {loop: app:main}
    upstream: {instance: node-a/app, values: [hostname]}

  - id: pin
    dials: {up: node-a/app:main}
`,
	}
	for name, data := range files {
		testfixture.WriteFile(t, filepath.Join(root, name), data)
	}
	return root
}

// Every reference kind migrate renames is written back to its file: the
// renamed snapshot and the root read again after the edits agree.
func TestRenameWritesEveryReferenceKind(t *testing.T) {
	root := renameRoot(t)
	loaded, err := inventory.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	inv := loaded.Clone()
	changes := resolve.Rename(inv, resolve.TargetContainerNetwork, map[string]string{"node-a/edge": "node-a/other"})
	changes = append(changes, resolve.Rename(inv, resolve.TargetRouteName, map[string]string{"r1/app.example.net": "new.example.net"})...)
	changes = append(changes, resolve.Rename(inv, resolve.TargetInstance, map[string]string{"node-a/app": "node-a/app2"})...)
	changes = append(changes, resolve.Rename(inv, resolve.TargetNetwork, map[string]string{"net-1": "net-2"})...)
	changes = append(changes, resolve.Rename(inv, resolve.TargetRouteOrSet, map[string]string{"r1": "r2"})...)
	changes = append(changes, resolve.Rename(inv, resolve.TargetProcess, map[string]string{"node-a/proc-1": "node-a/proc-2"})...)
	changes = append(changes, resolve.Rename(inv, resolve.TargetZone, map[string]string{"dev": "lab"})...)
	changes = append(changes, resolve.Rename(inv, resolve.TargetUser, map[string]string{"alice": "bob"})...)
	changes = append(changes, resolve.Rename(inv, resolve.TargetExport, map[string]string{"notify": "message"})...)
	m := migrationYAML{root: root, files: map[string]*migrationYAMLFile{}}
	for _, c := range changes {
		if err := m.applyChange(c, nil); err != nil {
			t.Fatal(err)
		}
	}
	for path, file := range m.files {
		data, err := encodeMigrationYAML(file.original, &file.doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, path), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	reread, err := inventory.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	process := reread.Nodes[0].ProcessDecls["proc-2"]
	if process.Upstream == nil || process.Upstream.Instance != "node-a/app2" {
		t.Fatalf("process upstream after migration: %+v", process.Upstream)
	}
	for _, k := range resolve.ReferenceKinds() {
		if !k.Renamed() {
			continue
		}
		var was, want, got []string
		k.Each(loaded, func(r resolve.Ref) { was = append(was, r.Value) })
		k.Each(inv, func(r resolve.Ref) { want = append(want, r.Value) })
		k.Each(reread, func(r resolve.Ref) { got = append(got, r.Value) })
		if slices.Equal(was, want) {
			t.Errorf("%s: the fixture renames none", k.Field)
		}
		if !slices.Equal(want, got) {
			t.Errorf("%s: renamed %v, file reads back %v", k.Field, want, got)
		}
	}
}
