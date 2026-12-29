package confgen

import (
	"path/filepath"
	"strings"
	"testing"
)

func loadDeployYAML(t *testing.T, content string) (*Deployment, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), DeployFilename)
	writeFile(t, path, content)
	return loadDeployment(path)
}

// loadContainer loads shared, the top level, over the container section
// section.
func loadContainer(t *testing.T, shared, section string) (*Container, error) {
	t.Helper()
	if section == "" {
		section = "{}"
	}
	d, err := loadDeployYAML(t, shared+"\ncontainer:\n  "+strings.ReplaceAll(section, "\n", "\n  ")+"\n")
	if err != nil {
		return nil, err
	}
	return d.Container, nil
}

func TestLoadContainer_ReadsEveryShape(t *testing.T) {
	d, err := loadContainer(t, "ports: {web: tcp, dns: both}\nenv_files: [app.env]\ndrop_capabilities: all", `mounts:
  conf: {target: /etc/app, mode: "0600"}
files:
  config.json: {target: /etc/app/config.json}
state:
  data: /data
  db: {target: /var/lib/db, named: true}
privileges: {devices: [/dev/net/tun]}
setup: setup.sh
defaults: {image: example:1, container_name: srv.app}
`)
	if err != nil {
		t.Fatal(err)
	}
	if d.Ports["dns"] != TransportBoth || len(d.EnvFiles) != 1 || !d.Drop.All() || len(d.Privileges.Devices) != 1 {
		t.Errorf("the top level did not reach the container: %+v", d.Shared)
	}
	if d.State["data"].Target != "/data" || d.State["data"].Named {
		t.Errorf("a bare state is a directory at that path: %+v", d.State["data"])
	}
	if !d.State["db"].Named {
		t.Errorf("state db: %+v", d.State["db"])
	}
}

func TestLoadContainer_OwnCompose(t *testing.T) {
	d, err := loadContainer(t, "start: manual", "compose: c.yaml\nsetup: s.sh\nteardown: t.sh\nfiles: {run: {mode: \"0700\"}}\ndefaults: {dir: /srv/x}\n")
	if err != nil {
		t.Fatal(err)
	}
	if d.Compose != "c.yaml" || !d.Manual() || d.Teardown != "t.sh" {
		t.Errorf("%+v", d)
	}
}

func TestLoadContainer_Refuses(t *testing.T) {
	for _, tc := range []struct{ name, shared, yaml, want string }{
		{"runtime traversal", "", "runtime: [../outside]", "leaves the instance"},
		{"runtime setup", "", "runtime: [etc]\nsetup: etc/setup.sh", "management file"},
		{"runtime external", "", "runtime: [etc]\nfiles: {etc/a: {host: /etc}}", "external file"},
		{"privileges once of the section", "", "privileges: {cap_add: [NET_ADMIN]}", "privileges.cap_add is no longer read"},
		{"a device", "", "privileges: {devices: [tun]}", "container: privileges.devices"},
		{"rights beside an own compose", "capabilities: [CAP_CHOWN]\nnew_privileges: false", "compose: c.yaml", "capabilities, new_privileges would be ignored"},
		{"a superuser beside an own compose", "", "compose: c.yaml\nsuperuser: it changes its user", "superuser would be ignored"},
		{"a superuser with every right", "", "superuser: it changes its user", "container: superuser: write drop_capabilities: all"},
		{"a superuser without a reason", "drop_capabilities: all", "superuser:", "container: superuser: write in one line why"},
		{"an empty reason", "drop_capabilities: all", `superuser: ""`, "container: superuser: write in one line why"},
		{"a reason that is no text", "drop_capabilities: all", "superuser: true", "container: superuser: write in one line why"},
		{"a transport", `ports: {web: http}`, "", "not tcp, udp or both"},
		{"a file of a mount placed elsewhere", "", "mounts: {conf: {target: /c}}\nfiles: {conf/a: {target: /a}}", "in mount conf, and placed elsewhere"},
		{"an env file of a mount", "env_files: [conf/a]", "mounts: {conf: {target: /c}}", "env_files: conf/a is in mount conf"},
		{"an env file listed twice", "env_files: [a, a]", "", "a is listed twice"},
		{"a shared field in the section", "", "ports: {web: tcp}", "field ports not found"},
		{"an env file in the section", "", "files: {a: {env_file: true}}", "field env_file not found"},
		{"a mount of the whole directory", "", "mounts: {.: {target: /c}}", "directory itself"},
		{"a mount inside a mount", "", "mounts: {conf: {target: /c}, conf/sub: {target: /d}}", "inside mounts.conf"},
		{"a mount that leaves the directory", "", "mounts: {../x: {target: /c}}", "leaves the instance's directory"},
		{"nested state", "", "state: {mnt/data: /data}", "expected a single name"},
		{"escaping state", "", "state: {..: /data}", "leaves the instance"},
		{"a mount inside state", "", "state: {data: /data}\nmounts: {data/conf: {target: /c}}", "mounts.data/conf is inside it"},
		{"a mount listing files", "", "mounts: {conf: {target: /c, files: [a]}}", "field files not found"},
		{"two places for one file", "", `files: {a: {host: /a, target: /a}}`, "exclude each other"},
		{"an env file placed elsewhere", "env_files: [a]", "files: {a: {target: /a}}", "in env_files, and placed elsewhere"},
		{"external without host", "", "files: {a: {external: true}}", "files.a: external is only for a file with host"},
		{"external beside target", "", "files: {a: {target: /a, external: true}}", "files.a: external is only for a file with host"},
		{"a mount without a target", "", `mounts: {conf: {mode: "0600"}}`, "target is required"},
		{"a privilege not allowed", "", `privileges: {network_mode: host}`, "not one of"},
		{"a deploy key not known", "", `defaults: {root: /srv}`, "unknown root"},
		{"an unknown key", "", `start: boot`, "not found"},
		{"a field its own compose would ignore", "ports: {web: tcp}\nenv_files: [a]", "compose: c.yaml\ndefaults: {image: x}", "defaults.image, env_files, ports would be ignored"},
		{"teardown without its own compose", "", `teardown: t.sh`, "only for a service that writes its own compose"},
		{"a runtime's own restart word", "restart: unless-stopped", "", `restart: "unless-stopped" is not always, on-failure or never`},
		{"restart among the defaults", "", "defaults: {restart: always}", "defaults.restart: write restart at the top level"},
		{"a run mode beside its own compose", "start: boot\nrestart: always\nstop_timeout: 10s", "compose: c.yaml", "restart, start, stop_timeout would be ignored"},
		{"its own compose placed elsewhere", "", "compose: c.yaml\nfiles: {c.yaml: {host: /etc}}", "placed elsewhere"},
		{"reload beside restart_on", "", "reload: [x]\nrestart_on: [a]", "reload and restart_on exclude each other"},
		{"restart_on leaving the directory", "", "restart_on: [../a]", "leaves the instance's directory"},
		{"restart_on beside its own compose", "", "compose: c.yaml\nrestart_on: [a]", "restart_on would be ignored"},
		{"compose_storage without its own compose", "", "compose_storage: {external: []}", "mark a volume external: true instead"},
		{"compose_storage without a list", "", "compose: c.yaml\ncompose_storage: {}", "external is required"},
		{"compose_storage with a null list", "", "compose: c.yaml\ncompose_storage: {external: }", "external is required"},
		{"a null compose_storage", "", "compose: c.yaml\ncompose_storage:", "external is required"},
		{"command beside its own compose", "", "compose: c.yaml\ncommand: []", "command would be ignored"},
		{"command as null", "", "command: null", "line 3: command must be a list of strings"},
		{"command as a scalar", "", "command: run", "line 3: arguments must be a list of strings"},
		{"command with a number", "", "command: [run,\n10]", "line 4: arguments must be strings"},
		{"entrypoint beside its own compose", "", "compose: c.yaml\nentrypoint: [run]", "entrypoint would be ignored"},
		{"entrypoint as null", "", "entrypoint: null", "line 3: entrypoint must be a list of strings"},
		{"entrypoint as null beside a command", "", "command: [run]\nentrypoint:", "line 4: entrypoint must be a list of strings"},
		{"entrypoint as a scalar", "", "entrypoint: run", "line 3: arguments must be a list of strings"},
		{"an empty entrypoint", "", "entrypoint: []", "line 3: a program must be named first"},
		{"an entrypoint without a program", "", "entrypoint: ['', run]", "a program must be named first"},
		{"check beside its own compose", "", "compose: c.yaml\ncheck: [x]", "check would be ignored"},
		{"an empty check argument", "", `check: [app, ""]`, "check[1] is empty"},
		{"an owner by name", "", "mounts: {conf: {target: /c, owner: mosq}}", "not a numeric uid"},
		{"setup inside a mount", "", "mounts: {c: {target: /c}}\nsetup: c/s.sh", "is in mounts.c"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := loadContainer(t, tc.shared, tc.yaml)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestContainerAssetMountValidation(t *testing.T) {
	const asset = `assets:
  - {github: example-org/project, version: latest, name: resources.tar.gz, destination: etc/resources}
`
	for _, tc := range []struct{ mounts, want string }{
		{"", "requires a read-only mount"},
		{"mounts: {etc/resources: {target: /app/resources, writable: true}}", "requires a read-only mount"},
		{"mounts: {etc/resources: {target: /app/resources}}\nstate: {etc: /data}", "overlaps state"},
		{"mounts: {etc/resources: {target: /app/resources}}", ""},
	} {
		_, err := loadContainer(t, asset, tc.mounts)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Fatalf("%q: %v", tc.mounts, err)
		}
	}
}

func TestLoadDeployment_Host(t *testing.T) {
	const host = "host:\n  binary: {name: app, path: /opt/example/app}\n  command: ['{bin}/app']\n"
	for _, tc := range []struct{ name, yaml, want string }{
		{"host alone", host, ""},
		{"both", "env_files: [app.env]\n" + host + "container: {}\n", ""},
		{"neither", "ports: {web: tcp}\n", "write a host section, a container section or both"},
		{"no command", "host: {binary: {name: app, path: /app}}\n", "host: binary.name and command are required"},
		{"another program on a platform", host + "  platforms: {darwin: {binary: {name: app, path: /usr/local/app}, requires: []}}\n", ""},
		{"a platform that replaces nothing", host + "  platforms: {darwin: {}}\n", "host.platforms.darwin: replaces nothing"},
		{"an empty field of a platform", host + "  platforms: {darwin: {requires: }}\n", "host.platforms.darwin.requires: is empty"},
		{"empty hooks of a platform", host + "  platforms: {darwin: {hooks: {}}}\n", "and {start: []} for hooks"},
		{"an empty binary of a platform", host + "  platforms: {darwin: {binary: {}}}\n", "host.platforms.darwin.binary: is empty"},
		{"a certificate not made on a platform", host + "  self_signed: {cert: a, key: b}\n  platforms: {darwin: {self_signed: {}}}\n", ""},
		{"an unknown field of a platform", host + "  platforms: {darwin: {binry: a}}\n", "field binry not found"},
		{"a platform in a platform", host + "  platforms: {darwin: {platforms: {}}}\n", "field platforms not found"},
		{"a hook by name", host + "  hooks: {start: [up]}\n", `host: hooks.start: program "up" is not a path`},
		{"a hook an expression chooses", host + "  hooks: {start: ['{{ (instance).values.hook }}']}\n", ""},
		{"a shared field in the section", host + "  env_files: [app.env]\n", "field env_files not found"},
		{"an asset outside etc", "assets: [{github: example-org/project, version: latest, name: a.tar.gz, destination: share}]\n" + host, "below etc/, and a container section beside this one mounts that same name"},
		{"an env file outside", "env_files: [../a]\n" + host, "leaves the instance"},
		{"no command beside an expression", "host: {binary: {name: app, path: '/{{ x }}'}}\n", "host: binary.name and command are required"},
		{"capabilities", "capabilities: [CAP_NET_ADMIN]\nnew_privileges: false\n" + host + "container: {compose: c.yaml}\n", ""},
		{"empty rights", "new_privileges:\n" + host, "new_privileges: is empty"},
		{"nothing to drop", "drop_capabilities:\n" + host, "drop_capabilities: is empty"},
		{"a wrong capability", "capabilities: [NET_ADMIN]\n" + host, "is not the name of a capability"},
		{"capabilities of the section", host + "  capabilities: [CAP_NET_ADMIN]\n", "host.capabilities is no longer read; write capabilities at the top level of the file, each by its plain name"},
		{"a misspelt propagation", host + "container: {volumes: [{source: /a, target: /b, propagation: rshraed}]}\n", `volumes[0]: propagation "rshraed" is not one of private`},
		{"a propagation an expression chooses", host + "container: {volumes: [{source: /a, target: /b, propagation: '{{ x }}'}]}\n", ""},
		{"an empty host", "host:\ncontainer: {}\n", "host: is empty"},
		{"an empty container", host + "container:\n", "container: is empty"},
		{"shared fields beside an own compose", "ports: {web: tcp}\nenv_files: [app.env]\n" + host + "container: {compose: c.yaml}\n", ""},
		{"a schedule", "schedule: {every: 1h}\n" + host + "container: {}\n", ""},
		{"a wrong schedule", "schedule: {every: 7m}\n" + host, "does not divide a day"},
		{"empty days", "schedule: {every: 1h, monthdays: }\n" + host, "schedule.monthdays is empty"},
		{"an empty schedule", "schedule:\n" + host, "schedule: is empty"},
		{"a restart of a schedule", "restart: always\nschedule: {every: 1h}\n" + host, "one with a schedule runs again at its next time"},
		{"hooks around a schedule", "schedule: {every: 1h}\n" + host + "  hooks: {stop: ['{bin}/down']}\n", "hooks and schedule exclude each other"},
		{"a schedule of the section", host + "  schedule: daily\n", "host.schedule is no longer read; write schedule at the top level"},
		{"a schedule beside an own compose", "start: boot\nstop_timeout: 10s\nschedule: {every: 1h}\n" + host + "container: {compose: c.yaml, run: run.sh}\n", ""},
		{"run without an own compose", host + "container: {run: run.sh}\n", "run is only for a service that writes its own compose"},
		{"a run mode beside an own compose", "start: boot\nrestart: never\n" + host + "container: {compose: c.yaml}\n", ""},
		{"an asset both sections share", "assets: [{github: example-org/project, version: latest, name: a.tar.gz, destination: etc/a}]\n" + host + "container: {mounts: {etc/a: {target: /a}}}\n", ""},
	} {
		d, err := loadDeployYAML(t, tc.yaml)
		if tc.want != "" {
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%s: got %v, want %q", tc.name, err, tc.want)
			}
		} else if err != nil || d.Host == nil || d.Host.Binary.Path != "/opt/example/app" {
			t.Errorf("%s: %+v, %v", tc.name, d, err)
		}
	}
}

// An instance's own volumes are checked as its service's are.
func TestCheckDeploy_Propagation(t *testing.T) {
	for value, want := range map[string]string{
		"rslave": "", "{{ x }}": "", "slaev": `instance "app-01": volumes[0]: propagation "slaev" is not one of private`,
	} {
		err := CheckDeploy(`instance "app-01"`, map[string]any{"volumes": []any{map[string]any{"source": "/a", "target": "/b", "propagation": value}}})
		if (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", value, err, want)
		}
	}
}

func TestLoadDeployment_GoSettingExpression(t *testing.T) {
	const text = "host:\n  binary: {name: app, go: {package: example.test/a, version: v1, settings: {GOARM: VALUE}}}\n  command: ['{bin}/app']\n"
	if _, err := loadDeployYAML(t, strings.Replace(text, "VALUE", "'{{ x }}'", 1)); err != nil {
		t.Errorf("an expression: %v", err)
	}
	if _, err := loadDeployYAML(t, strings.Replace(text, "VALUE", "'6 7'", 1)); err == nil || !strings.Contains(err.Error(), `go.settings.GOARM: "6 7" is not a value`) {
		t.Errorf("no value: %v", err)
	}
}
