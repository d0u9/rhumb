package confgen

import (
	"path/filepath"
	"strings"
	"testing"
)

func loadDockerYAML(t *testing.T, content string) (*Docker, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), DockerFilename)
	writeFile(t, path, content)
	return loadDocker(path)
}

func TestLoadDocker_ReadsEveryShape(t *testing.T) {
	d, err := loadDockerYAML(t, `
ports: {web: tcp, dns: both}
mounts:
  conf: {target: /etc/app, mode: "0600"}
files:
  app.env: {env_file: true}
  config.json: {target: /etc/app/config.json}
state:
  data: /data
  db: {target: /var/lib/db, named: true}
privileges: {cap_add: [NET_ADMIN]}
setup: setup.sh
defaults: {image: example:1, container_name: srv.app}
`)
	if err != nil {
		t.Fatal(err)
	}
	if d.State["data"].Target != "/data" || d.State["data"].Named {
		t.Errorf("a bare state is a directory at that path: %+v", d.State["data"])
	}
	if !d.State["db"].Named {
		t.Errorf("state db: %+v", d.State["db"])
	}
}

func TestLoadDocker_OwnCompose(t *testing.T) {
	d, err := loadDockerYAML(t, "compose: c.yaml\noneshot: true\nsetup: s.sh\nteardown: t.sh\nfiles: {run: {mode: \"0700\"}}\ndefaults: {dir: /srv/x}\n")
	if err != nil {
		t.Fatal(err)
	}
	if d.Compose != "c.yaml" || !d.OneShot || d.Teardown != "t.sh" {
		t.Errorf("%+v", d)
	}
}

func TestLoadDocker_Refuses(t *testing.T) {
	for _, tc := range []struct{ name, yaml, want string }{
		{"runtime traversal", "runtime: [../outside]", "leaves the instance"},
		{"runtime setup", "runtime: [etc]\nsetup: etc/setup.sh", "management file"},
		{"runtime external", "runtime: [etc]\nfiles: {etc/a: {host: /etc}}", "external file"},
		{"a transport", `ports: {web: http}`, "not tcp, udp or both"},
		{"a file of a mount placed elsewhere", "mounts: {conf: {target: /c}}\nfiles: {conf/a: {env_file: true}}", "in mount conf, and placed elsewhere"},
		{"a mount of the whole directory", "mounts: {.: {target: /c}}", "directory itself"},
		{"a mount inside a mount", "mounts: {conf: {target: /c}, conf/sub: {target: /d}}", "inside mounts.conf"},
		{"a mount that leaves the directory", "mounts: {../x: {target: /c}}", "leaves the instance's directory"},
		{"nested state", "state: {mnt/data: /data}", "expected a single name"},
		{"escaping state", "state: {..: /data}", "leaves the instance"},
		{"a mount inside state", "state: {data: /data}\nmounts: {data/conf: {target: /c}}", "mounts.data/conf is inside it"},
		{"a mount listing files", "mounts: {conf: {target: /c, files: [a]}}", "write each output as <mount>/<file>"},
		{"two places for one file", `files: {a: {env_file: true, target: /a}}`, "exclude each other"},
		{"a mount without a target", `mounts: {conf: {mode: "0600"}}`, "target is required"},
		{"a privilege not allowed", `privileges: {network_mode: host}`, "not one of"},
		{"a deploy key not known", `defaults: {root: /srv}`, "unknown root"},
		{"an unknown key", `start: always`, "not found"},
		{"a field its own compose would ignore", "compose: c.yaml\nports: {web: tcp}\ndefaults: {image: x}", "defaults.image, ports would be ignored"},
		{"oneshot without its own compose", `oneshot: true`, "only for a service that writes its own compose"},
		{"its own compose placed elsewhere", "compose: c.yaml\nfiles: {c.yaml: {host: /etc}}", "placed elsewhere"},
		{"reload beside restart_on", "reload: [x]\nrestart_on: [a]", "reload and restart_on exclude each other"},
		{"the old restart_on_change", "restart_on_change: true", "restart_on_change is now restart_on"},
		{"restart_on leaving the directory", "restart_on: [../a]", "leaves the instance's directory"},
		{"restart_on with oneshot", "compose: c.yaml\noneshot: true\nrestart_on: [a]", "restart_on"},
		{"command beside its own compose", "compose: c.yaml\ncommand: []", "command would be ignored"},
		{"command as null", "command: null", "list of strings"},
		{"command as a scalar", "command: run", "list of strings"},
		{"command with a number", "command: [run, 10]", "arguments must be strings"},
		{"check beside its own compose", "compose: c.yaml\ncheck: [x]", "check would be ignored"},
		{"an empty check argument", `check: [app, ""]`, "check[1] is empty"},
		{"an owner by name", "mounts: {conf: {target: /c, owner: mosq}}", "not a numeric uid"},
		{"setup inside a mount", "mounts: {c: {target: /c}}\nsetup: c/s.sh", "is in mounts.c"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := loadDockerYAML(t, tc.yaml)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

// A service starts its containers from docker.yaml or from deploy/, never
// both: two descriptions of one container would disagree sooner or later.
func TestLoad_RefusesDockerBesideDeploy(t *testing.T) {
	root := t.TempDir()
	svc := filepath.Join(root, ServicesDir, "app")
	writeFile(t, filepath.Join(svc, ManifestFilename), "template: t.tmpl\ndefaults: document\noutput: app.conf\nauth: none\n")
	writeFile(t, filepath.Join(svc, DeployDir, ManifestFilename), "defaults: document\nfiles: [{template: c.tmpl, output: compose.yaml}]\n")
	writeFile(t, filepath.Join(svc, DockerFilename), "defaults: {image: example:1}\n")
	r, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	s := r.Services[0]
	if s.Docker != nil || !strings.Contains(problemMessage(r, s.Dir, DockerFilename), "also holds deploy/") {
		t.Fatalf("Docker = %v, docker manifest problem = %q", s.Docker, problemMessage(r, s.Dir, DockerFilename))
	}
}

func TestDockerAssetMountValidation(t *testing.T) {
	const asset = `assets:
  - {github: example-org/project, version: latest, name: resources.tar.gz, destination: etc/resources}
`
	for _, tc := range []struct{ mounts, want string }{
		{"", "requires a read-only mount"},
		{"mounts: {etc/resources: {target: /app/resources, writable: true}}", "requires a read-only mount"},
		{"mounts: {etc/resources: {target: /app/resources}}\nstate: {etc: /data}", "overlaps state"},
		{"mounts: {etc/resources: {target: /app/resources}}", ""},
	} {
		_, err := loadDockerYAML(t, asset+tc.mounts)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Fatalf("%q: %v", tc.mounts, err)
		}
	}
}
