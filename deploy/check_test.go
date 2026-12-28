package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/argv"
	"github.com/d0u9/rhumb/internal/privilege"
)

const checkManifest = `schema: 1
node: home
instance: app-01
service: app
runtime: docker
files:
  - {path: conf/app.conf, place: conf/app.conf, mode: "0644"}
  - {path: main.conf, place: main.conf, mode: "0644"}
  - {path: app.env, place: mnt/app.env, mode: "0600"}
ports:
  - {name: web, port: 80, bind: [127.0.0.1], transport: tcp}
capabilities: [CAP_NET_ADMIN]
networks:
  - {name: apps, subnet: 172.29.0.0/24}
container:
  dir: DIR
  name: srv.app
  hostname: srv.app
  image: example:1
  env_files: [mnt/app.env]
  mounts:
    - {source: DIR/conf, target: /etc/app, ro: true, create: true}
    - {source: DIR/main.conf, target: /etc/main.conf, ro: true}
    - {source: DIR/data, target: /data, create: true, state: true}
    - {source: /media, target: /media, propagation: rslave}
  volumes: {db: /var/lib/db}
  privileges: {read_only: true}
  check: [app, --check, /etc/app/app.conf]
`

func checkBundle(t *testing.T, dir string, conf string) string {
	t.Helper()
	return buildCheckBundle(t, checkManifest, dir, conf)
}

func buildCheckBundle(t *testing.T, manifest, dir, conf string) string {
	t.Helper()
	src := t.TempDir()
	os.MkdirAll(filepath.Join(src, "conf"), 0o755)
	os.WriteFile(filepath.Join(src, "conf", "app.conf"), []byte(conf), 0o600)
	os.WriteFile(filepath.Join(src, "main.conf"), []byte("main\n"), 0o600)
	os.WriteFile(filepath.Join(src, "app.env"), []byte("A=1\n"), 0o600)
	os.WriteFile(filepath.Join(src, bundle.ManifestFile), []byte(strings.ReplaceAll(manifest, "DIR", dir)), 0o600)
	dst := filepath.Join(t.TempDir(), "b")
	if err := Build(src, dst, Options{}); err != nil {
		t.Fatal(err)
	}
	return dst
}

// The check's compose file is the instance's container reading the staged
// bundle, able to write nothing and reach nothing, running the check.
func TestBuild_CheckCompose(t *testing.T) {
	b := checkBundle(t, "/srv/docker/app", "a\n")
	var doc struct {
		Services map[string]map[string]any `yaml:"services"`
		Networks map[string]any            `yaml:"networks"`
	}
	data := readString(t, filepath.Join(b, "compose.check.yaml"))
	if err := yaml.Unmarshal([]byte(data), &doc); err != nil {
		t.Fatal(err)
	}
	svc := doc.Services[CheckService]
	if svc == nil || len(doc.Services) != 1 || doc.Networks != nil {
		t.Fatalf("services %v, networks %v:\n%s", doc.Services, doc.Networks, data)
	}
	for _, key := range []string{"container_name", "ports", "networks", "cap_add", "restart"} {
		if _, ok := svc[key]; ok {
			t.Errorf("check service has %s", key)
		}
	}
	if svc["network_mode"] != "none" || svc["image"] != "example:1" {
		t.Errorf("network_mode %v, image %v", svc["network_mode"], svc["image"])
	}
	if got := strings.Join(toStrings(svc["entrypoint"]), " ") + " | " + strings.Join(toStrings(svc["command"]), " "); got != "app | --check /etc/app/app.conf" {
		t.Errorf("entrypoint | command = %s", got)
	}
	stage := "/srv/docker/app/.rhumb-next"
	if got := strings.Join(toStrings(svc["env_file"]), " "); got != stage+"/mnt/app.env" {
		t.Errorf("env_file = %s", got)
	}
	sources := map[string]string{}
	for _, v := range svc["volumes"].([]any) {
		m := v.(map[string]any)
		if m["read_only"] != true {
			t.Errorf("writable in the check: %v", m)
		}
		sources[m["target"].(string)] = m["source"].(string)
	}
	for target, want := range map[string]string{
		"/etc/app": stage + "/conf", "/etc/main.conf": stage + "/main.conf",
		"/data": "/srv/docker/app/data", "/media": "/media", "/var/lib/db": "db",
	} {
		if sources[target] != want {
			t.Errorf("%s reads %q, want %q", target, sources[target], want)
		}
	}
	if !exists(filepath.Join(b, "compose.check.yaml")) {
		t.Fatal("no compose.check.yaml")
	}
	if b := buildRestartBundle(t, "/srv/docker/dns", false); exists(filepath.Join(b, "compose.check.yaml")) || strings.Contains(readString(t, filepath.Join(b, "ctl")), "run_check") {
		t.Error("a bundle without check carries one")
	}
}

// A check has no capability its program lacks and none beyond what every container
// gets, and gains none as it runs, also when the service writes superuser.
func TestCheckCompose_Rights(t *testing.T) {
	all := privilege.Drop{privilege.All}
	for _, tc := range []struct {
		superuser string
		rights    privilege.Privileges
		add, drop []string
	}{
		{"", privilege.Privileges{}, nil, nil},
		{"", privilege.Privileges{Capabilities: []string{"CAP_SYS_ADMIN"}}, nil, nil},
		{"", privilege.Privileges{Drop: privilege.Drop{"CAP_CHOWN"}}, nil, []string{"CHOWN"}},
		{"", privilege.Privileges{Drop: all}, nil, []string{"ALL"}},
		{"it changes its user", privilege.Privileges{Drop: all}, nil, []string{"ALL"}},
		{"it changes its user", privilege.Privileges{Drop: all, Capabilities: []string{"CAP_SYS_ADMIN", "CAP_SETUID"}}, []string{"SETUID"}, []string{"ALL"}},
	} {
		m, err := bundle.Parse([]byte(checkManifest))
		if err != nil {
			t.Fatal(err)
		}
		m.Privileges, m.Container.Superuser = tc.rights, tc.superuser
		before := m.Clone()
		data, err := CheckCompose(m, "/srv/example/.stage")
		if err != nil {
			t.Errorf("%+v: %v", tc, err)
			continue
		}
		if !reflect.DeepEqual(m, before) {
			t.Errorf("%+v: the manifest was changed", tc)
		}
		var doc struct {
			Services map[string]struct {
				Add      []string `yaml:"cap_add"`
				Drop     []string `yaml:"cap_drop"`
				Security []string `yaml:"security_opt"`
			}
		}
		if err := yaml.Unmarshal(data, &doc); err != nil {
			t.Fatal(err)
		}
		svc := doc.Services[CheckService]
		if !slices.Equal(svc.Add, tc.add) || !slices.Equal(svc.Drop, tc.drop) || !slices.Contains(svc.Security, "no-new-privileges:true") {
			t.Errorf("%+v: the check has %+v", tc, svc)
		}
	}
}

// mountsOf decodes the volumes of a compose file's one service, by target,
// and its top-level volumes.
func mountsOf(t *testing.T, data []byte) (map[string]map[string]any, map[string]any) {
	t.Helper()
	var doc struct {
		Services map[string]struct {
			Volumes []map[string]any `yaml:"volumes"`
		} `yaml:"services"`
		Volumes map[string]any `yaml:"volumes"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Services) != 1 {
		t.Fatalf("services in:\n%s", data)
	}
	mounts := map[string]map[string]any{}
	for _, svc := range doc.Services {
		for _, v := range svc.Volumes {
			mounts[v["target"].(string)] = v
		}
	}
	return mounts, doc.Volumes
}

// State another mount lies inside is absent from the check, since its mount
// points cannot be created in it read-only; other state stays, read-only. The
// instance itself mounts all of it, writable.
func TestCheckCompose_StateHoldingMounts(t *testing.T) {
	const dir, stage = "/srv/example", "/srv/example/.stage"
	file := bundle.Mount{Source: dir + "/mnt/app.conf", Target: "/config/app.conf", ReadOnly: true}
	plugins := bundle.Mount{Source: dir + "/mnt/plugins", Target: "/config/plugins", ReadOnly: true, Create: true}
	empty := bundle.Mount{Source: dir + "/mnt/extra", Target: "/config/extra", ReadOnly: true, Create: true, AllowEmpty: true}
	at := func(mt bundle.Mount, target string) bundle.Mount { mt.Target = target; return mt }
	for name, tt := range map[string]struct {
		state  string
		others []bundle.Mount
		kept   bool
	}{
		"file inside":             {"/config", []bundle.Mount{file}, false},
		"directory inside":        {"/config", []bundle.Mount{plugins}, false},
		"directory without files": {"/config", []bundle.Mount{empty}, false},
		"trailing slash":          {"/config/", []bundle.Mount{file}, false},
		"nothing inside":          {"/config", []bundle.Mount{at(file, "/etc/app.conf")}, true},
		"sibling with the prefix": {"/config", []bundle.Mount{at(file, "/config-old/app.conf")}, true},
		"other case":              {"/config", []bundle.Mount{at(file, "/Config/app.conf")}, true},
		"state inside the mount":  {"/config/plugins/data", []bundle.Mount{plugins}, true},
	} {
		for _, named := range []bool{false, true} {
			kind := map[bool]string{false: "directory", true: "named volume"}[named]
			t.Run(name+"/"+kind, func(t *testing.T) {
				c := &bundle.Container{Name: "example", Dir: dir, Image: "example:1", Check: []string{"validate"}, Mounts: tt.others}
				if named {
					c.Volumes = map[string]string{"data": tt.state}
				} else {
					c.Mounts = append(c.Mounts, bundle.Mount{Source: dir + "/mnt/data", Target: tt.state, Create: true, State: true})
				}
				m := bundle.Manifest{Container: c, Files: []bundle.File{
					{Path: "app.conf", Place: "mnt/app.conf"}, {Path: "plugins/a.conf", Place: "mnt/plugins/a.conf"},
				}}
				data, err := CheckCompose(m, stage)
				if err != nil {
					t.Fatal(err)
				}
				mounts, volumes := mountsOf(t, data)
				state, kept := mounts[tt.state]
				if kept != tt.kept || kept && state["read_only"] != true {
					t.Errorf("state in the check: %v, want it kept %v", state, tt.kept)
				}
				if _, declared := volumes["data"]; declared != (named && tt.kept) {
					t.Errorf("top-level volumes of the check: %v", volumes)
				}
				for _, mt := range tt.others {
					want := stage + strings.TrimPrefix(mt.Source, dir)
					if got := mounts[mt.Target]; got["source"] != want || got["read_only"] != true {
						t.Errorf("%s in the check: %v, want %s read-only", mt.Target, got, want)
					}
				}

				data, err = Compose(m)
				if err != nil {
					t.Fatal(err)
				}
				mounts, _ = mountsOf(t, data)
				if state, ok := mounts[tt.state]; !ok || state["read_only"] == true {
					t.Errorf("state in the instance: %v, want it writable", state)
				}
			})
		}
	}
}

// Any mount inside state leaves the state out, not only the bundle's: other
// state, or a machine's path. Those inner mounts stay, read-only and from where
// the instance reads them, and the manifest is left as it was.
func TestCheckCompose_StateHoldingOtherMounts(t *testing.T) {
	m := bundle.Manifest{Container: &bundle.Container{
		Name: "example", Dir: "/srv/example", Image: "example:1", Check: []string{"validate"},
		Mounts: []bundle.Mount{
			{Source: "/srv/example/mnt/outer", Target: "/outer", Create: true, State: true},
			{Source: "/srv/example/mnt/inner", Target: "/outer/inner", Create: true, State: true},
			{Source: "/media", Target: "/library/media"},
		},
		Volumes: map[string]string{"library": "/library", "cache": "/outer/cache"},
	}}
	data, err := CheckCompose(m, "/srv/example/.stage")
	if err != nil {
		t.Fatal(err)
	}
	mounts, volumes := mountsOf(t, data)
	want := map[string]string{"/outer/inner": "/srv/example/mnt/inner", "/library/media": "/media", "/outer/cache": "cache"}
	if len(mounts) != len(want) {
		t.Errorf("mounts of the check: %v", mounts)
	}
	for target, source := range want {
		if got := mounts[target]; got["source"] != source || got["read_only"] != true {
			t.Errorf("%s in the check: %v, want %s read-only", target, got, source)
		}
	}
	if _, ok := volumes["cache"]; !ok || len(volumes) != 1 {
		t.Errorf("top-level volumes of the check: %v", volumes)
	}
	if len(m.Container.Mounts) != 3 || len(m.Container.Volumes) != 2 {
		t.Errorf("the manifest changed: %+v", m.Container)
	}
}

// ctl names the state a check cannot read, and says nothing when it reads all.
func TestCtl_CheckNamesUnreadState(t *testing.T) {
	for target, want := range map[string]bool{"/etc": true, "/data": false} {
		root := t.TempDir()
		dir := filepath.Join(root, "app")
		b := buildCheckBundle(t, strings.Replace(checkManifest, "target: /data,", "target: "+target+",", 1), dir, "good\n")
		env := []string{"COMPOSE=" + fakeCheckCompose(t, root, dir), "PATH=" + fakeDocker(t) + ":" + os.Getenv("PATH")}
		out, err := ctlRun(t, b, env, "check")
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if got := strings.Contains(string(out), "the check cannot read the state at container path "+target+": another mount lies inside it"); got != want {
			t.Errorf("state at %s named %v, want %v:\n%s", target, got, want, out)
		}
		if !want && strings.Contains(string(out), "cannot read the state") {
			t.Errorf("state named although the check reads it:\n%s", out)
		}
	}
}

// fakeCheckCompose answers run with the staged app.conf's verdict: a
// configuration reading "bad" fails. It records what it was asked.
func fakeCheckCompose(t *testing.T, root, dir string) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), "compose")
	os.WriteFile(f, []byte(`#!/bin/sh
shift 4
echo "$*" >> '`+root+`/calls'
case $1 in
ps) echo id ;;
run) grep -q bad '`+dir+`/.rhumb-next/conf/app.conf' && exit 1; exit 0 ;;
esac
exit 0
`), 0o755)
	return f
}

// install checks the new files before it replaces any, and a failed check
// leaves the instance as it was; with nothing to change it does not check;
// ./ctl check checks and changes nothing.
func TestCtl_CheckBeforeInstall(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "app")
	env := []string{"COMPOSE=" + fakeCheckCompose(t, root, dir), "PATH=" + fakeDocker(t) + ":" + os.Getenv("PATH")}
	calls := filepath.Join(root, "calls")
	run := func(b string, wantErr bool, args ...string) string {
		t.Helper()
		os.Remove(calls)
		if args[0] == "install" {
			args = append(args, "--accept-external-storage")
		}
		out, err := ctlRun(t, b, env, args...)
		if (err != nil) != wantErr {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		c, _ := os.ReadFile(calls)
		return out + string(c)
	}

	run(checkBundle(t, dir, "good 1\n"), false, "install")
	if got := readString(t, filepath.Join(dir, "conf/app.conf")); got != "good 1\n" {
		t.Fatalf("installed %q", got)
	}
	if out := run(checkBundle(t, dir, "good 1\n"), false, "install"); strings.Contains(out, "run --rm") {
		t.Errorf("checked with nothing to change:\n%s", out)
	}

	commandBundle := checkBundle(t, dir, "good 1\n")
	composePath := filepath.Join(commandBundle, "compose.yaml")
	compose := readString(t, composePath)
	if err := os.WriteFile(composePath, []byte(strings.Replace(compose, "    image:", "    command: [run]\n    image:", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if out := run(commandBundle, false, "install"); !strings.Contains(out, "run --rm") {
		t.Errorf("command-only install skipped check:\n%s", out)
	}

	out := run(checkBundle(t, dir, "bad\n"), true, "install")
	if !strings.Contains(out, "the check failed; nothing was installed") {
		t.Errorf("output:\n%s", out)
	}
	if got := readString(t, filepath.Join(dir, "conf/app.conf")); got != "good 1\n" {
		t.Errorf("a failed check replaced app.conf with %q", got)
	}
	if strings.Contains(out, "up -d") || exists(filepath.Join(dir, ".rhumb-next")) {
		t.Errorf("a failed check started the container or left its stage:\n%s", out)
	}

	b := checkBundle(t, dir, "good 2\n")
	if out := run(b, false, "check"); !strings.Contains(out, "the check passed") || !strings.Contains(out, "run --rm --no-deps -T check") {
		t.Errorf("ctl check:\n%s", out)
	}
	if got := readString(t, filepath.Join(dir, "conf/app.conf")); got != "good 1\n" {
		t.Errorf("ctl check installed %q", got)
	}
	run(b, false, "install")
	if got := readString(t, filepath.Join(dir, "conf/app.conf")); got != "good 2\n" {
		t.Errorf("a passed check installed %q", got)
	}

	// Removing a file the last install placed is a change too.
	old := filepath.Join(dir, "old.conf")
	os.WriteFile(old, []byte("x\n"), 0o600)
	placed := filepath.Join(dir, ".rhumb-placed")
	os.WriteFile(placed, []byte(readString(t, placed)+old+"\n"), 0o600)
	if out := run(b, false, "install"); !strings.Contains(out, "run --rm") || exists(old) {
		t.Errorf("removing a stale file was not checked, or it was kept:\n%s", out)
	}
	if out := run(b, false, "install"); strings.Contains(out, "run --rm") {
		t.Errorf("checked with nothing to change:\n%s", out)
	}
}

func TestCtl_CheckNeverDeletesVolumes(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "app")
	vols := filepath.Join(root, "vols")
	os.WriteFile(vols, []byte("other_db\n"), 0o600)
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "docker"), []byte(`#!/bin/sh
case "$1 $2" in
"image inspect") echo 1000 ;;
"volume ls") cat '`+vols+`' ;;
"volume inspect") eval "v=\${$#}"; echo "${v#*_}" ;;
"volume rm") grep -vx "$3" '`+vols+`' > '`+vols+`.new'; mv '`+vols+`.new' '`+vols+`' ;;
esac
exit 0
`), 0o755)
	compose := filepath.Join(t.TempDir(), "compose")
	os.WriteFile(compose, []byte(`#!/bin/sh
shift 4
[ "$1" != run ] || printf 'app_db\nconcurrent_db\n' >> '`+vols+`'
exit 0
`), 0o755)
	b := checkBundle(t, dir, "good\n")
	out, err := ctlRun(t, b, []string{"COMPOSE=" + compose, "PATH=" + bin + ":" + os.Getenv("PATH")}, "check")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := readString(t, vols); got != "other_db\napp_db\nconcurrent_db\n" {
		t.Errorf("volumes after the check: %q", got)
	}
	os.WriteFile(vols, []byte("other_db\napp_db\n"), 0o600)
	if out, err := ctlRun(t, b, []string{"COMPOSE=" + compose, "PATH=" + bin + ":" + os.Getenv("PATH")}, "check"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := readString(t, vols); got != "other_db\napp_db\napp_db\nconcurrent_db\n" {
		t.Errorf("a volume that existed before the check is gone: %q", got)
	}
}

func TestCompose_ReplacesTheProgramButNotInTheCheck(t *testing.T) {
	m := bundle.Manifest{Container: &bundle.Container{Name: "example", Dir: "/srv/example", Image: "example:1", Entrypoint: argv.Program{"/bin/sh", "-c", `exec app "$HOME"`}, Check: []string{"validate"}}}
	run, err := Compose(m)
	if err != nil || !strings.Contains(string(run), "entrypoint:") || !strings.Contains(string(run), `exec app "$$HOME"`) || strings.Contains(string(run), "command:") {
		t.Fatalf("compose = %s, err = %v", run, err)
	}
	check, err := CheckCompose(m, "/srv/example/stage")
	if err != nil || strings.Contains(string(check), "exec app") || !strings.Contains(string(check), "validate") {
		t.Fatalf("check compose = %s, err = %v", check, err)
	}
	m.Container.Entrypoint = nil
	if run, err = Compose(m); err != nil || strings.Contains(string(run), "entrypoint:") {
		t.Fatalf("compose without an entrypoint = %s, err = %v", run, err)
	}
}

func TestCommandIsIndependentOfCheck(t *testing.T) {
	args := argv.List{"run", "two words", "$ARG", ""}
	m := bundle.Manifest{Container: &bundle.Container{Name: "example", Dir: "/srv/example", Image: "example:1", Command: &args, Check: []string{"validate"}}}
	run, err := Compose(m)
	if err != nil || !strings.Contains(string(run), "two words") || !strings.Contains(string(run), "$$ARG") {
		t.Fatalf("compose = %s, err = %v", run, err)
	}
	check, err := CheckCompose(m, "/srv/example/stage")
	if err != nil || strings.Contains(string(check), "command:") || !strings.Contains(string(check), "validate") {
		t.Fatalf("check compose = %s, err = %v", check, err)
	}
}

func TestCtl_ReportsExistingAnonymousVolumeBeforeInstall(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "app")
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(`#!/bin/sh
case "$1 $2" in
"image inspect") case "$*" in *Config.User*) echo 1000 ;; esac ;;
"info --format") ;;
"container ls") echo srv.app ;;
"container inspect") echo "volume /volumes/unknown /cache" ;;
*) exit 1 ;;
esac
`), 0755); err != nil {
		t.Fatal(err)
	}
	b := checkBundle(t, dir, "good\n")
	cmd := exec.Command("sh", filepath.Join(b, "ctl"), "install", "--accept-empty-data")
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "COMPOSE=false")
	cmd.Stdin = strings.NewReader("y\n")
	data, err := cmd.CombinedOutput()
	out := string(data)
	if err == nil || !strings.Contains(out, "--accept-external-storage") || !strings.Contains(out, "/volumes/unknown /cache") || exists(dir) {
		t.Fatalf("expected refusal before installation: %v %s", err, out)
	}
}

// ./ctl check pulls a missing image first: compose never pulls one.
func TestCtl_CheckPullsAMissingImage(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "app")
	bin, pulls := t.TempDir(), filepath.Join(root, "pulls")
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(`#!/bin/sh
case "$1 $2" in
"image inspect") [ -f "$PULLS" ] && echo 1000 ;;
"pull "*) echo "$2" >>"$PULLS" ;;
esac
`), 0o755); err != nil {
		t.Fatal(err)
	}
	env := []string{"COMPOSE=" + fakeCheckCompose(t, root, dir), "PATH=" + bin + ":" + os.Getenv("PATH"), "PULLS=" + pulls}
	if out, err := ctlRun(t, checkBundle(t, dir, "good\n"), env, "check"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := readString(t, pulls); got != "example:1\n" {
		t.Fatalf("pulled %q", got)
	}
}
