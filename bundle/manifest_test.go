package bundle

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/internal/argv"
	"github.com/d0u9/rhumb/internal/hostprogram"
	"github.com/d0u9/rhumb/internal/limits"
	"github.com/d0u9/rhumb/internal/logging"
	"github.com/d0u9/rhumb/internal/platform"
	"github.com/d0u9/rhumb/internal/privilege"
	"github.com/d0u9/rhumb/internal/releaseasset"
	"github.com/d0u9/rhumb/internal/runmode"
	"github.com/d0u9/rhumb/internal/schedule"
)

// Exercise every schema field, including mutually exclusive container
// shapes (generated compose and service-owned compose) in one codec probe.
func TestManifestContract_AllFields(t *testing.T) {
	// No definition writes more than one; the encoding is what is held here.
	assets := []releaseasset.ReleaseAsset{{GitHub: "example-org/project", Version: "1", Tag: "v{version}", Name: "resources.tar.gz", URL: "https://example.com/resources.tar.gz", SHA256: "00", Destination: "etc/resources", Overlay: map[string]string{"settings.json": "run.sh"}, Required: []string{"settings.json"}}}
	allSources := hostprogram.Sources{Release: &hostprogram.Release{GitHub: "example/project", Version: "1", Tag: "v{version}", Member: "example",
		URL: "example-{target}.tar.gz", Targets: map[string]string{"linux/amd64": "linux"}}, Go: &hostprogram.GoSource{Package: "example.com/tool", Version: "v1.0.0", Settings: map[string]string{"GOARM": "6"}}, Package: "example", Path: "/usr/bin/example"}
	want := Manifest{
		Schema: 1, Node: "node-1", Instance: "example-01", Service: "example", Runtime: "docker",
		Platform: "linux/amd64", ServiceManager: "systemd", Download: "install", Profile: "example-profile", Routes: []string{"example-route"},
		Dir:         "/opt/example",
		DirRoot:     "/opt",
		Commands:    "/usr/local/bin",
		Files:       []File{{Path: "run.sh", Executable: true, Place: "tools/run.sh", Mode: "0700", External: true}},
		Ports:       []Port{{Name: "web", Port: 8443, Bind: []string{"192.0.2.10"}, HostPort: 9443, Published: "web.example.com", Transport: "tcp"}},
		Networks:    []Network{{Name: "example-net", Subnet: "10.0.0.0/24", Gateway: "10.0.0.1", Address: "10.0.0.2"}},
		NetworkOf:   platform.NodeNetwork,
		Gateways:    []Network{{Name: "apps", Subnet: "10.2.0.0/24", Gateway: "10.2.0.1", Address: "10.2.0.3"}},
		NodeGateway: "10.0.0.1",
		Memberships: []Membership{{Network: "home", Subnet: "10.1.0.0/24", Gateway: "10.1.0.1", Parent: "lan0", IP: "10.1.0.21", MAC: "02:00:00:00:00:21", IPv6: true}},
		Accounts:    map[string]Account{"alice": {UID: 1001, GID: 1002, Group: "example"}},
		Account:     "alice",
		Limits: &limits.Limits{Memory: &limits.Limit{Max: 1 << 30, Written: "1g"}, Swap: &limits.Limit{Written: "0"},
			CPUs: &limits.Limit{Max: 1500, Written: "1.5"}, PIDs: &limits.Limit{Written: limits.Unlimited}, OpenFiles: &limits.Limit{Max: 4096, Written: "4096"}},
		Host: &hostprogram.Service{
			Program: hostprogram.Program{
				Packages: map[string]hostprogram.SystemPackage{"example": {"apt": {"": {Name: "example", Version: "1.0"}}, "dnf": {"fedora-44": {Name: "example", Version: "1.0"}}}},
				Binary:   hostprogram.Binary{Name: "example", Sources: allSources},
				Tools:    []hostprogram.Binary{{Name: "helper", Sources: allSources}}, Command: []string{"{bin}/example"},
				Requires: []string{"curl"}, Expose: []string{"example"},
				Notice: []string{"{bin}/notice"},
			},
			Assets: assets, EnvFiles: []string{"example.env"}, Ships: []string{"notice"}, Platform: "linux/amd64",
		},
		Mode:       runmode.Mode{Start: "manual", Restart: "on-failure", StopTimeout: "30s"},
		Privileges: privilege.Privileges{Capabilities: []string{"CAP_NET_BIND_SERVICE"}, Drop: privilege.Drop{privilege.All}, New: new(false)},
		Schedule:   &schedule.Schedule{Every: "15m", At: schedule.Times{"03:00"}, Weekdays: []string{"mon"}, Monthdays: []int{1}, CatchUp: true},
		Container: &Container{
			Assets: assets,
			Dir:    "/srv/example", Name: "example-01", Hostname: "host-a", Image: "example:1", User: "1001:1002",
			Logging: &logging.Logging{Driver: "json-file", Options: map[string]string{"max-file": "3"}},
			DNS:     []string{"192.0.2.53"}, EnvFiles: []string{"example.env"}, Environment: map[string]string{"EXAMPLE": "value"},
			Mounts:     []Mount{{Source: "/srv/example/conf", Target: "/etc/example", ReadOnly: true, Propagation: "rslave", Create: true, AllowEmpty: true, State: true, External: true, Mode: "0700", FileMode: "0600", Owner: "1001:1002"}},
			Volumes:    map[string]string{"example-data": "/data"},
			Privileges: &privilege.Container{Devices: []string{"/dev/example"}, Sysctls: map[string]string{"net.example": "1"}, ReadOnly: true, Tmpfs: []string{"/run"}, SecurityOpt: []string{"seccomp=unconfined"}},
			Entrypoint: argv.Program{"/bin/example-start"},
			Command:    new(argv.List{"example", "run"}),
			Reload:     []string{"kill", "-HUP", "1"}, RestartOn: []string{"run.sh"}, Check: []string{"example", "check"}, Setup: "setup.sh", Superuser: "it changes its user",
			ComposeStorage: &ComposeStorage{External: []string{"/srv/www"}},
			Compose:        "custom.yaml", Run: "run.sh", Teardown: "teardown.sh",
		},
	}
	want.Host.Hooks.Start, want.Host.Hooks.Stop = []string{"{bin}/up"}, []string{"{bin}/down"}
	// Adding a writer field requires giving it a value here, so a new field
	// cannot quietly escape the contract check behind omitempty.
	assertManifestFieldsSet(t, reflect.ValueOf(want))
	want.Container.Compose = ""
	data, err := Encode(want)
	if err != nil {
		t.Fatal(err)
	}
	// A frozen schema-1 document catches a tag, order or omitempty change;
	// a round trip through the live type alone cannot.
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
	got, err := Parse(frozen)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Parse = %#v, want %#v", got, want)
	}
	clone := got.Clone()
	if !reflect.DeepEqual(clone, want) {
		t.Fatalf("Clone = %#v, want %#v", clone, want)
	}
	clone.Container.Superuser, clone.Container.Mounts[0].Source, clone.Files[0].Path = "", "", ""
	if !reflect.DeepEqual(got, want) {
		t.Error("a change to the clone reached the manifest")
	}
}

func assertManifestFieldsSet(t *testing.T, v reflect.Value) {
	t.Helper()
	if v.Type() == reflect.TypeFor[limits.Limit]() {
		return // A limit of 0 is a value.
	}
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

func TestParseValidation(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"schema", "schema: 2\nnode: node-1\ninstance: example-01\nservice: example\n", "manifest.yaml: schema 2, this build reads 1"},
		{"node", "schema: 1\ninstance: example-01\nservice: example\n", "manifest.yaml: node, instance and service are required"},
		{"instance", "schema: 1\nnode: node-1\nservice: example\n", "manifest.yaml: node, instance and service are required"},
		{"service", "schema: 1\nnode: node-1\ninstance: example-01\n", "manifest.yaml: node, instance and service are required"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.body))
			if err == nil || err.Error() != tc.want {
				t.Fatalf("Parse error = %v, want %s", err, tc.want)
			}
		})
	}
}

func TestReadAndLooseParse(t *testing.T) {
	frozen, err := os.ReadFile(filepath.Join("testdata", "manifest.golden"))
	if err != nil {
		t.Fatal(err)
	}
	want, err := Parse(frozen)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ManifestFile), frozen, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Read(dir)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Read = %#v, %v; want %#v", got, err, want)
	}
	got, err = Parse(append(frozen, []byte("future_field: ignored\n")...))
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("loose Parse = %#v, %v; want %#v", got, err, want)
	}
}

func TestParseRejectsInvalidCommands(t *testing.T) {
	const base = "schema: 1\nnode: node-a\ninstance: app\nservice: example\ncontainer:\n"
	for _, tc := range []struct{ body, want string }{
		{"  command: [run, 4]\n", "line 6: arguments must be strings"},
		{"  command: null\n", "line 6: command must be a list of strings"},
		{"  command: [run, null]\n", "line 6: arguments must be strings"},
		{"  command: [run]\n  compose: app.yaml\n", "cannot appear beside compose"},
		{`  command: ["bad\0arg"]` + "\n", "line 6: arguments cannot contain NUL"},
		{"  entrypoint: null\n", "line 6: entrypoint must be a list of strings"},
		{"  entrypoint: []\n", "line 6: a program must be named first"},
		{"  entrypoint: ['']\n", "line 6: a program must be named first"},
		{"  entrypoint: [run, 4]\n", "line 6: arguments must be strings"},
		{"  entrypoint: [run]\n  compose: app.yaml\n", "cannot appear beside compose"},
	} {
		if _, err := Parse([]byte(base + tc.body)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: got %v, want %q", tc.body, err, tc.want)
		}
	}
}

// A manifest written before schedule moved is refused: read as it is, its
// program would keep running.
func TestParse_RefusesAnOldSchedule(t *testing.T) {
	const old = "schema: 1\nnode: node-1\ninstance: a\nservice: a\nruntime: host\nhost: {binary: {name: a, path: /a}, command: [/a], schedule: daily}\n"
	if _, err := Parse([]byte(old)); err == nil || !strings.Contains(err.Error(), "host.schedule is no longer read") {
		t.Errorf("got %v", err)
	}
}

func TestParse_MovedRights(t *testing.T) {
	const head = "schema: 1\nnode: node-1\ninstance: app-01\nservice: app\n"
	for _, old := range []string{
		"host: {capabilities: [CAP_NET_ADMIN]}\n",
		"container: {privileges: {cap_drop: [ALL]}}\n",
		"container: {privileges: {security_opt: [\"no-new-privileges:true\"]}}\n",
	} {
		if _, err := Parse([]byte(head + old)); err == nil || !strings.Contains(err.Error(), "is no longer read") || !strings.HasSuffix(err.Error(), "; then export it again") {
			t.Errorf("%s: %v", old, err)
		}
	}
}
