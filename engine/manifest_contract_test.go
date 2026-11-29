package engine

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/deploy"
	"gopkg.in/yaml.v3"
)

// These three fields are already written by engine but ignored by deploy.
// Keep the loss explicit until M2 unifies the schemas; do not fix it in M0.
type manifestContract struct {
	deploy.Manifest `yaml:",inline"`
	Root            string                     `yaml:"root"`
	Accounts        map[string]manifestAccount `yaml:"accounts"`
	Deploy          map[string]any             `yaml:"deploy"`
}

func checkManifestContract(t *testing.T, data []byte, want DeployManifest) {
	t.Helper()
	var written DeployManifest
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&written); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(written, want) {
		t.Fatalf("written manifest = %#v, want %#v", written, want)
	}

	var strict manifestContract
	dec = yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&strict); err != nil {
		t.Fatal(err)
	}
	got, err := deploy.ParseManifest(data)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, strict.Manifest) {
		t.Fatalf("ParseManifest = %#v, strict reader = %#v", got, strict.Manifest)
	}
	if strict.Root != want.Root || !reflect.DeepEqual(strict.Accounts, want.Accounts) || !reflect.DeepEqual(strict.Deploy, want.Deploy) {
		t.Fatal("engine-only fields changed")
	}

	// Re-encode the reader into the writer's shape to compare every nested
	// value, including fields deploy currently does not use.
	readBytes, err := yaml.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var read DeployManifest
	if err := yaml.Unmarshal(readBytes, &read); err != nil {
		t.Fatal(err)
	}
	want.Root, want.Accounts, want.Deploy = "", nil, nil
	// The reader emits empty collections instead of omitting them. Compare
	// through the writer's omitempty tags so nil and empty are equivalent.
	readYAML, err := yaml.Marshal(read)
	if err != nil {
		t.Fatal(err)
	}
	wantYAML, err := yaml.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(readYAML, wantYAML) {
		t.Fatalf("reader lost values:\n%s\nwant:\n%s", readYAML, wantYAML)
	}

	// ParseManifest has no strict mode today. Pin the strict decoder's
	// existing refusal as well as the public parser's silent field loss.
	dec = yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var raw deploy.Manifest
	err = dec.Decode(&raw)
	var missing []string
	if strict.Root != "" {
		missing = append(missing, "root")
	}
	if len(strict.Accounts) != 0 {
		missing = append(missing, "accounts")
	}
	if len(strict.Deploy) != 0 {
		missing = append(missing, "deploy")
	}
	if len(missing) == 0 && err != nil {
		t.Fatal(err)
	}
	if len(missing) != 0 {
		typeErr, ok := err.(*yaml.TypeError)
		if !ok || len(typeErr.Errors) != len(missing) {
			t.Fatalf("strict parsing = %v, want only missing %v", err, missing)
		}
		for _, key := range missing {
			if !strings.Contains(err.Error(), "field "+key+" not found") {
				t.Fatalf("strict parsing = %v, want missing %s", err, key)
			}
		}
	}
}

// Exercise every schema field, including mutually exclusive container
// shapes (generated compose and service-owned compose) in one codec probe.
func TestManifestContract_AllFields(t *testing.T) {
	want := DeployManifest{
		Schema: 1, Node: "node-1", Instance: "example-01", Service: "example", Runtime: "docker",
		Platform: "linux/amd64", Download: "install", Profile: "example-profile", Routes: []string{"example-route"},
		Root: "/srv/example", Dir: "/opt/example",
		Files:    []manifestFile{{Path: "run.sh", Executable: true, Place: "tools/run.sh", Mode: "0700"}},
		Ports:    []manifestPort{{Name: "web", Port: 8443, Bind: []string{"192.0.2.10"}, HostPort: 9443, Published: "web.example.com", Transport: "tcp"}},
		Networks: []manifestNetwork{{Name: "example-net", Subnet: "10.0.0.0/24", Gateway: "10.0.0.1", Address: "10.0.0.2"}},
		Accounts: map[string]manifestAccount{"alice": {UID: 1001, GID: 1002, Group: "example"}},
		Deploy:   map[string]any{"image": "example:1"},
		Container: &manifestContainer{
			Dir: "/srv/example", Name: "example-01", Hostname: "host-a", Image: "example:1", Restart: "unless-stopped", User: "1001:1002",
			DNS: []string{"192.0.2.53"}, EnvFiles: []string{"example.env"}, Environment: map[string]string{"EXAMPLE": "value"},
			Mounts:  []manifestMount{{Source: "/srv/example/conf", Target: "/etc/example", ReadOnly: true, Propagation: "rslave", Create: true, Mode: "0700", Owner: "1001:1002"}},
			Volumes: map[string]string{"example-data": "/data"}, Privileges: map[string]any{"read_only": true},
			Reload: []string{"kill", "-HUP", "1"}, RestartOn: []string{"run.sh"}, Check: []string{"example", "check"}, Setup: "setup.sh",
			Compose: "custom.yaml", OneShot: true, Teardown: "teardown.sh",
		},
	}
	// Adding a writer field requires giving it a value here, so a new field
	// cannot quietly escape the contract check behind omitempty.
	assertManifestFieldsSet(t, reflect.ValueOf(want))
	data, err := encodeManifest("node-1/example-01", want)
	if err != nil {
		t.Fatal(err)
	}
	// A frozen schema-1 document catches coordinated tag changes in both
	// production types; a round trip through live types alone cannot.
	// There is no -update for it on purpose: the format changes in place,
	// so edit the golden by hand, in the same commit, only when the change
	// to the manifest format is meant.
	frozen, err := os.ReadFile(filepath.Join("testdata", "manifest.golden"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, frozen) {
		t.Fatalf("manifest encoding differs from the schema-1 golden:\n%s", data)
	}
	checkManifestContract(t, frozen, want)
	if ManifestFile != deploy.ManifestFile || ManifestSchema != deploy.Schema {
		t.Fatal("manifest constants differ")
	}
}

func assertManifestFieldsSet(t *testing.T, v reflect.Value) {
	t.Helper()
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			t.Fatal("unset manifest pointer")
		}
		assertManifestFieldsSet(t, v.Elem())
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Field(i).IsZero() {
				t.Fatalf("unset manifest field %s.%s", v.Type(), v.Type().Field(i).Name)
			}
			assertManifestFieldsSet(t, v.Field(i))
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			assertManifestFieldsSet(t, v.Index(i))
		}
	case reflect.Map:
		for _, key := range v.MapKeys() {
			assertManifestFieldsSet(t, v.MapIndex(key))
		}
	case reflect.Interface:
		if v.IsNil() {
			t.Fatal("unset manifest interface value")
		}
		assertManifestFieldsSet(t, v.Elem())
	}
}

func TestManifestContract_RenderAll(t *testing.T) {
	for _, runtime := range []string{"host", "docker"} {
		t.Run(runtime, func(t *testing.T) {
			m := treeRoot(t, treeDocker)
			if err := os.WriteFile(filepath.Join(m.RootPath, "services/app/bundle/setup.sh"), []byte("echo setup\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			node := "id: srv\nhost: host-a\nplatform: linux/amd64\ndownload: install\nruntime: " + runtime + "\n"
			if runtime == "docker" {
				node += "containers: [{name: example-net, subnet: 10.0.0.0/24, gateway: 10.0.0.1}]\naccounts: {alice: {uid: 1001, gid: 1002, group: example}}\n"
			}
			node += "instances:\n  - id: app-01\n    service: app\n    ports: {web: {port: 8443, published: web.example.com}}\n"
			if runtime == "docker" {
				node += "    containers: {example-net: 10.0.0.2}\n"
				docker := treeDocker + `
ports: {web: tcp}
environment: {EXAMPLE: value}
privileges: {read_only: true}
restart_on: [conf/app.json]
check: [example, check]
setup: setup.sh
volumes: [{source: /srv/example-data, target: /data, ro: true, propagation: rslave}]
state: {cache: {target: /cache, named: true}}
`
				docker = strings.Replace(docker, "defaults: {image: example:1}", "defaults: {image: 'example:1', restart: unless-stopped, account: alice, dns: [192.0.2.53]}", 1)
				if err := os.WriteFile(filepath.Join(m.RootPath, "services/app/docker.yaml"), []byte(docker), 0o600); err != nil {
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
			if len(l.ServiceProblems) != 0 {
				t.Fatalf("invalid test service: %v", l.ServiceProblems)
			}
			m.Data = l
			files, err := m.RenderAll([]string{"srv/app-01"})
			if err != nil {
				t.Fatal(err)
			}
			want := DeployManifest{
				Schema: 1, Node: "srv", Instance: "app-01", Service: "app", Runtime: runtime, Platform: "linux/amd64", Download: "install",
				Ports: []manifestPort{{Name: "web", Port: 8443, Bind: []string{"203.0.113.10"}, Published: "web.example.com"}},
				Files: []manifestFile{
					{Path: "conf/app.json"}, {Path: "conf/logo.png"}, {Path: "conf/raw.json"}, {Path: "input.json"}, {Path: "setup.sh", Executable: true}, {Path: "tools/helper", Executable: true}, {Path: "tools/run.sh", Executable: true},
				},
			}
			if runtime == "host" {
				want.Dir = "/opt/example"
			} else {
				want.Ports[0].Transport = "tcp"
				want.Networks = []manifestNetwork{{Name: "example-net", Subnet: "10.0.0.0/24", Gateway: "10.0.0.1", Address: "10.0.0.2"}}
				want.Accounts = map[string]manifestAccount{"alice": {UID: 1001, GID: 1002, Group: "example"}}
				for i := range want.Files {
					f := &want.Files[i]
					f.Place, f.Mode = f.Path, "0644"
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
				want.Container = &manifestContainer{
					Dir: "/srv/docker/app", Name: "app-01", Hostname: "app-01", Image: "example:1",
					Restart: "unless-stopped", User: "1001:1002", DNS: []string{"192.0.2.53"},
					Environment: map[string]string{"EXAMPLE": "value"}, Privileges: map[string]any{"read_only": true},
					RestartOn: []string{"conf/app.json"}, Check: []string{"example", "check"}, Setup: "setup.sh",
					Volumes: map[string]string{"cache": "/cache"},
					Mounts: []manifestMount{
						{Source: "/srv/docker/app/conf", Target: "/etc/app", ReadOnly: true, Create: true},
						{Source: "/srv/docker/app/tools", Target: "/opt/tools", ReadOnly: true, Create: true, Mode: "0700", Owner: "1000:1000"},
						{Source: "/srv/example-data", Target: "/data", ReadOnly: true, Propagation: "rslave"},
					},
				}
			}
			count := 0
			for _, f := range files {
				if filepath.Base(f.Path) == ManifestFile {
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
