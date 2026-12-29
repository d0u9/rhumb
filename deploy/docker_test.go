package deploy

import (
	"cmp"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/platform"
	"github.com/d0u9/rhumb/internal/privilege"
)

const dockerManifest = `schema: 1
node: home
instance: app-01
service: app
runtime: docker
files:
  - {path: app.conf, place: conf/app.conf, mode: "0600"}
  - {path: app.env, place: mnt/app.env, mode: "0600"}
  - {path: setup.sh, place: setup.sh, mode: "0644"}
ports:
  - {name: dns, port: 53, bind: [10.0.0.1], transport: both}
  - {name: web, port: 80, bind: [10.0.0.1, 127.0.0.1], host_port: 8080, transport: tcp}
  - {name: admin, port: 81, bind: [], transport: tcp}
networks:
  - {name: apps, subnet: 172.29.0.0/24}
  - {name: dmz, subnet: 172.31.0.0/24, gateway: 172.31.0.1, address: 172.31.0.10}
memberships:
  - {network: home, subnet: 10.0.0.0/24, gateway: 10.0.0.254, parent: lan0, ip: 10.0.0.21, mac: "02:00:00:00:00:21"}
container:
  dir: /srv/docker/app
  name: srv.app
  hostname: srv.app
  image: example:1
  user: "1000:1000"
  env_files: [mnt/app.env]
  environment: {MODE: prod}
  mounts:
    - {source: /srv/docker/app/conf, target: /etc/app, ro: true, create: true, mode: "0700"}
    - {source: /media, target: /media, propagation: rslave}
  volumes: {data: /var/lib/app}
  privileges: {sysctls: {net.ipv4.ip_forward: 1}}
  reload: [app, reload]
  setup: setup.sh
`

func writeDockerExport(t *testing.T) string {
	t.Helper()
	src := t.TempDir()
	for _, f := range []string{"app.conf", "app.env", "setup.sh"} {
		os.WriteFile(filepath.Join(src, f), []byte("NAME="+f+"\n"), 0o600)
	}
	os.WriteFile(filepath.Join(src, bundle.ManifestFile), []byte(dockerManifest), 0o600)
	return src
}

func TestCompose_WritesEveryPartOfTheContainer(t *testing.T) {
	m, err := bundle.Read(writeDockerExport(t))
	if err != nil {
		t.Fatal(err)
	}
	out, err := Compose(m)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Services map[string]map[string]any `yaml:"services"`
		Networks map[string]map[string]any `yaml:"networks"`
		Volumes  map[string]any            `yaml:"volumes"`
	}
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	svc := doc.Services["srv.app"]
	if svc == nil {
		t.Fatalf("no service srv.app:\n%s", out)
	}
	ports := strings.Join(toStrings(svc["ports"]), " ")
	for _, want := range []string{"10.0.0.1:53:53/tcp", "10.0.0.1:53:53/udp", "10.0.0.1:8080:80/tcp", "127.0.0.1:8080:80/tcp"} {
		if !strings.Contains(ports, want) {
			t.Errorf("ports %s lack %s", ports, want)
		}
	}
	if strings.Contains(ports, ":81/") {
		t.Errorf("a port bound nowhere is published: %s", ports)
	}
	if got := toStrings(svc["env_file"]); len(got) != 1 || got[0] != "/srv/docker/app/mnt/app.env" {
		t.Errorf("env_file = %v", got)
	}
	if svc["user"] != "1000:1000" || svc["sysctls"] == nil {
		t.Errorf("user or privileges missing:\n%s", out)
	}
	nets := svc["networks"].(map[string]any)
	if nets["dmz"].(map[string]any)["ipv4_address"] != "172.31.0.10" {
		t.Errorf("dmz address: %v", nets["dmz"])
	}
	home := nets["home"].(map[string]any)
	if home["ipv4_address"] != "10.0.0.21" || home["mac_address"] != "02:00:00:00:00:21" || home["gw_priority"] != 1 || doc.Networks["home"]["external"] != true {
		t.Errorf("membership of home: %v", home)
	}
	if home["driver_opts"] != nil {
		t.Errorf("IPv6 is enabled on home, which does not ask for it: %v", home)
	}
	if doc.Networks["apps"]["external"] != true {
		t.Errorf("networks are external: %v", doc.Networks)
	}
	if _, ok := doc.Volumes["data"]; !ok {
		t.Errorf("named volume data is not declared: %v", doc.Volumes)
	}
	if !strings.Contains(string(out), "propagation: rslave") || !strings.Contains(string(out), "read_only: true") {
		t.Errorf("mount options lost:\n%s", out)
	}
}

// What the program may do is said once for every platform, and the compose file
// says it in Compose's words, beside what only a container can be given.
func TestCompose_Privileges(t *testing.T) {
	m, _ := bundle.Read(writeDockerExport(t))
	m.Privileges = privilege.Privileges{Capabilities: []string{"CAP_NET_RAW"}, Drop: privilege.Drop{privilege.All}, New: new(false)}
	m.Container.Privileges = &privilege.Container{SecurityOpt: []string{"seccomp=unconfined"}, ReadOnly: true,
		Devices: []string{"/dev/example"}, Sysctls: map[string]string{"net.example": "1"}, Tmpfs: []string{"/run"}}
	keys := func() string {
		out, err := yaml.Marshal(composePrivileges(m))
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	want := `cap_add:
    - NET_RAW
cap_drop:
    - ALL
devices:
    - /dev/example
read_only: true
security_opt:
    - seccomp=unconfined
    - no-new-privileges:true
sysctls:
    net.example: "1"
tmpfs:
    - /run
`
	if got := keys(); got != want {
		t.Errorf("got:\n%s", got)
	}
	if len(m.Container.Privileges.SecurityOpt) != 1 {
		t.Error("the manifest was changed")
	}
	m.Privileges, m.Container.Privileges = privilege.Privileges{Drop: privilege.Drop{"CAP_CHOWN"}}, nil
	// Without a reason to be the superuser, no container gains rights.
	if got := keys(); got != "cap_drop:\n    - CHOWN\nsecurity_opt:\n    - no-new-privileges:true\n" {
		t.Errorf("got:\n%s", got)
	}
	m.Privileges, m.Container.Superuser = privilege.Privileges{Drop: privilege.Drop{privilege.All}}, "it changes its user"
	if got := keys(); got != "cap_drop:\n    - ALL\n" {
		t.Errorf("got:\n%s", got)
	}
}

// The plan says whom the program runs as where a reader would not expect it: a
// capability does not reach a program of another user by itself.
func TestDescribe_Identity(t *testing.T) {
	const reason, image = "May run as the container's superuser: it changes its user", "Runs as the user of its image; ctl refuses one that is the superuser"
	for _, tc := range []struct {
		user, superuser string
		capabilities    []string
		want            []string
	}{
		{"1000:1000", "", nil, nil},
		{"1000:1000", "", []string{"CAP_NET_ADMIN"}, []string{"Runs as 1000:1000, which gets none of CAP_NET_ADMIN"}},
		{"1000:1000", "it changes its user", []string{"CAP_NET_ADMIN"}, []string{reason, "Runs as 1000:1000, which has CAP_NET_ADMIN only when the image passes that on"}},
		{"", "it changes its user", []string{"CAP_NET_ADMIN"}, []string{reason}},
		{"", "", nil, []string{image}},
	} {
		m, _ := bundle.Read(writeDockerExport(t))
		m.Drop, m.Capabilities = privilege.Drop{privilege.All}, tc.capabilities
		m.Container.User, m.Container.Superuser = tc.user, tc.superuser
		if d := Describe(m, Options{}); d.Err != nil || !slices.Equal(d.Plan[1:], tc.want) {
			t.Errorf("%+v: %+v", tc, d)
		}
	}
}

// ctl runs an image that starts its program as the superuser only for a service that
// says why, or where that is another user of the machine, and else changes nothing.
func TestCtl_ImageUser(t *testing.T) {
	const superuser, unknown = "runs its program as the superuser", "Cannot tell whom the image"
	for _, tc := range []struct{ user, security, more, want string }{
		{"", "", "", superuser}, {"root", "", "", superuser}, {"0", "", "", superuser}, {"0:0", "", "", superuser},
		{"root:staff", "", "", superuser}, {"00", "", "", superuser}, {":1000", "", "", superuser}, {"", "unknown", "", superuser},
		{"unknown", "", "", unknown},
		{"1000", "", "", ""}, {"100", "", "", ""}, {"node", "", "", ""}, {"10001:0", "", "", ""},
		{"", "name=rootless", "", ""}, {"root", "name=userns", "", ""},
		{"root", "", "  user: \"1000:1000\"\n", ""}, {"root", "", "  superuser: it changes its user\n", ""},
	} {
		root, bin := t.TempDir(), t.TempDir()
		dir := filepath.Join(root, "app")
		src, b := t.TempDir(), filepath.Join(t.TempDir(), "b")
		writeGoldenInput(t, filepath.Join(src, bundle.ManifestFile), []byte("schema: 1\nnode: node-1\ninstance: app-01\nservice: app\nruntime: docker\ndrop_capabilities: all\ncontainer:\n  dir: "+dir+"\n  name: srv.app\n  hostname: srv.app\n  image: example:1\n"+tc.more), 0o600)
		if err := Build(src, b, Options{}); err != nil {
			t.Fatal(err)
		}
		writeGoldenInput(t, filepath.Join(bin, "docker"), []byte(`#!/bin/sh
case "$*" in
*Config.User*) [ "$IMAGE_USER" != unknown ] || exit 1; echo "$IMAGE_USER" ;;
*SecurityOptions*) [ "$SECURITY" != unknown ] || exit 1; echo "$SECURITY" ;;
*State.Status*) echo running 0 0/1 ;;
esac
`), 0o755)
		env := []string{"COMPOSE=" + fakeCompose(t, root), "PATH=" + bin + ":" + os.Getenv("PATH"), "IMAGE_USER=" + tc.user, "SECURITY=" + tc.security}
		verbs := []string{"install"}
		if tc.want != "" {
			verbs = []string{"install", "start", "restart"}
		}
		for _, verb := range verbs {
			out, err := ctlRun(t, b, env, verb, "--yes")
			if tc.want == "" && (err != nil || !exists(dir)) || tc.want != "" && (err == nil || !strings.Contains(out, tc.want) || exists(dir) || exists(filepath.Join(root, "calls"))) {
				t.Errorf("%s %+v: %v\n%s", verb, tc, err, out)
			}
		}
	}
}

func TestDescribe_ContainerMounts(t *testing.T) {
	for _, tc := range []struct {
		platform string
		mount    bundle.Mount
		want     string
	}{
		{"linux/amd64", bundle.Mount{Propagation: "rslave", Owner: "1000"}, ""},
		{"", bundle.Mount{Propagation: "rslave", Owner: "1000"}, ""},
		{"linux/amd64", bundle.Mount{Propagation: "slaves"}, `propagation "slaves" is not one of`},
		{"darwin/arm64", bundle.Mount{Propagation: "rslave"}, "propagation works on a Linux machine only"},
		{"darwin/arm64", bundle.Mount{Owner: "1000"}, "sees no owner"},
		{"darwin/arm64", bundle.Mount{}, ""},
	} {
		m, _ := bundle.Read(writeDockerExport(t))
		m.Platform, m.Memberships = tc.platform, nil
		tc.mount.Source, tc.mount.Target = "/media", "/media"
		m.Container.Mounts = []bundle.Mount{tc.mount}
		err := Describe(m, Options{}).Err
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s %+v: got %v, want %q", tc.platform, tc.mount, err, tc.want)
		}
	}
}

// A container on its node's network joins none and publishes nothing, and ctl
// creates the container networks at whose gateway it listens.
func TestCompose_NodeNetwork(t *testing.T) {
	m, err := bundle.Read(writeDockerExport(t))
	if err != nil {
		t.Fatal(err)
	}
	m.Memberships, m.Networks, m.NetworkOf = nil, nil, platform.NodeNetwork
	m.Gateways = []bundle.Network{{Name: "apps", Subnet: "172.29.0.0/24", Gateway: "172.29.0.1"}}
	doc, err := composeDoc(m)
	if err != nil {
		t.Fatal(err)
	}
	svc := doc["services"].(map[string]any)[m.Container.Name].(map[string]any)
	if svc["network_mode"] != "host" || svc["ports"] != nil || svc["networks"] != nil || doc["networks"] != nil {
		t.Errorf("compose = %v", doc)
	}
	ctl, err := renderDockerCtl(m, "rhumb", "rhumb")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"network_create 'apps' '172.29.0.0/24' '172.29.0.1'", "cannot give a container the machine's own network"} {
		if !strings.Contains(string(ctl), want) {
			t.Errorf("ctl does not hold %q", want)
		}
	}
	m.Platform = "darwin/arm64"
	if err := Describe(m, Options{}).Err; err == nil || !strings.Contains(err.Error(), "on a Linux machine only") {
		t.Errorf("another platform: %v", err)
	}
}

func TestBuild_DockerBundle(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "b")
	if err := Build(writeDockerExport(t), dst, Options{}); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"ctl", "compose.yaml", "manifest.yaml", "files/app.conf", "files/app.env", "files/setup.sh"} {
		if _, err := os.Stat(filepath.Join(dst, f)); err != nil {
			t.Errorf("bundle lacks %s", f)
		}
	}
	if got := readString(t, filepath.Join(dst, "files", "app.env")); got != "NAME=\"app.env\"\n" {
		t.Errorf("env file: %q", got)
	}
	ctl, _ := os.ReadFile(filepath.Join(dst, "ctl"))
	for _, want := range []string{
		"network_create 'dmz' '172.31.0.0/24' '172.31.0.1'",
		"member_network_create 'home' '10.0.0.0/24' '10.0.0.254' 'lan0'",
		"! member_network_fits 'home' '10.0.0.0/24' '10.0.0.254' 'lan0'",
		"make_parents '/srv/docker/app/conf'\n\tgive_dirs '/srv/docker/app/conf'\n\tset_dir_mode 0700 '/srv/docker/app/conf'",
		"place 'app.conf' '/srv/docker/app/conf/app.conf' 0600",
		"compose exec 'srv.app' 'app' 'reload'",
		"CONTAINER='srv.app' sh ./'setup.sh'",
	} {
		if !strings.Contains(string(ctl), want) {
			t.Errorf("ctl lacks %q", want)
		}
	}
	if strings.Contains(string(ctl), "mkdir -p '/media'") {
		t.Error("ctl creates a mount source it does not own")
	}
	if out, err := exec.Command("sh", "-n", filepath.Join(dst, "ctl")).CombinedOutput(); err != nil {
		t.Fatalf("ctl does not parse: %s", out)
	}
}

func TestBuild_RefusesAContainerWithoutOne(t *testing.T) {
	src := t.TempDir()
	os.WriteFile(filepath.Join(src, bundle.ManifestFile), []byte("schema: 1\nnode: n\ninstance: i\nservice: s\nruntime: docker\n"), 0o600)
	err := Build(src, t.TempDir(), Options{})
	if err == nil || !strings.Contains(err.Error(), "no container section in deploy.yaml") {
		t.Fatalf("got %v", err)
	}
}

func toStrings(v any) []string {
	var out []string
	list, _ := v.([]any)
	for _, x := range list {
		s, _ := x.(string)
		out = append(out, s)
	}
	return out
}

// A service that writes its own compose file: the bundle carries that file as
// compose.yaml, and a one-shot project is set up but not brought up.
func TestBuild_OwnCompose(t *testing.T) {
	src := t.TempDir()
	own := "services:\n  step:\n    image: example:1\n    profiles: [manual]\n"
	for f, body := range map[string]string{"compose.yaml": own, "run": "run\n", "setup.sh": "setup\n", "teardown.sh": "teardown\n"} {
		os.WriteFile(filepath.Join(src, f), []byte(body), 0o600)
	}
	os.WriteFile(filepath.Join(src, bundle.ManifestFile), []byte(`schema: 1
node: home
instance: job-01
service: job
runtime: docker
files:
  - {path: compose.yaml, mode: "0644"}
  - {path: run, place: run, mode: "0700"}
  - {path: setup.sh, place: setup.sh, mode: "0644"}
  - {path: teardown.sh, place: teardown.sh, mode: "0644"}
networks:
  - {name: apps, subnet: 172.29.0.0/24}
start: manual
container:
  dir: /srv/docker/job
  compose: compose.yaml
  setup: setup.sh
  teardown: teardown.sh
`), 0o600)
	dst := filepath.Join(t.TempDir(), "b")
	if err := Build(src, dst, Options{}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dst, "compose.yaml")); string(got) != own {
		t.Errorf("compose.yaml is not the service's own:\n%s", got)
	}
	ctl, _ := os.ReadFile(filepath.Join(dst, "ctl"))
	_, install, _ := strings.Cut(string(ctl), "\ninstall)")
	install, _, _ = strings.Cut(install, ";;\n")
	for _, want := range []string{
		"network_create 'apps' '172.29.0.0/24'\n",
		"place 'run' '/srv/docker/job/run' 0700",
		"(cd \"$DIR\" && as_user CHANGED=\"$(changed_env)\" RUNTIME=\"$RUNTIME\" sh ./'setup.sh')",
		"(cd \"$DIR\" && as_user RUNTIME=\"$RUNTIME\" sh ./'teardown.sh')\n\tcompose down",
	} {
		if !strings.Contains(string(ctl), want) {
			t.Errorf("ctl lacks %q", want)
		}
	}
	if strings.Contains(install, "compose up") || strings.Contains(install, "place 'compose.yaml'") {
		t.Errorf("install of a one-shot project:\n%s", install)
	}
	if out, err := exec.Command("sh", "-n", filepath.Join(dst, "ctl")).CombinedOutput(); err != nil {
		t.Fatalf("ctl does not parse: %s", out)
	}
}

// restartManifest is an invented DNS server that reads its configuration only
// at start: install restarts it when a placed file changed.
func restartManifest(dir string, restart bool) string {
	return `schema: 1
node: host-a
instance: example-dns
service: example-dns
runtime: docker
files:
  - {path: dns.conf, place: conf/dns.conf, mode: "0644"}
container:
  dir: ` + dir + `
  name: srv.example-dns
  hostname: srv.example-dns
  image: example:1
  user: alice
` + restartOn(restart)
}

func restartOn(restart bool) string {
	if !restart {
		return ""
	}
	return "  restart_on: [dns.conf]\n"
}

func buildRestartBundle(t *testing.T, dir string, restart bool, extra ...string) string {
	t.Helper()
	src := t.TempDir()
	os.WriteFile(filepath.Join(src, "dns.conf"), []byte("zone a\n"), 0o600)
	os.WriteFile(filepath.Join(src, bundle.ManifestFile), []byte(restartManifest(dir, restart)+strings.Join(extra, "")), 0o600)
	dst := filepath.Join(t.TempDir(), "b")
	if err := Build(src, dst, Options{}); err != nil {
		t.Fatal(err)
	}
	return dst
}

func TestBuild_RestartOnlyWithRestartOn(t *testing.T) {
	const branch = "compose restart 'srv.example-dns'"
	on, _ := os.ReadFile(filepath.Join(buildRestartBundle(t, "/srv/docker/dns", true), "ctl"))
	if !strings.Contains(string(on), branch) {
		t.Errorf("ctl lacks %q:\n%s", branch, on)
	}
	off, _ := os.ReadFile(filepath.Join(buildRestartBundle(t, "/srv/docker/dns", false), "ctl"))
	if strings.Contains(string(off), "compose restart") {
		t.Errorf("ctl restarts without restart_on")
	}
}

// The fake compose keeps the configuration its process read at start, so
// successful installs must update that state, including after a failed attempt.
func TestCtl_RestartsOnlyWhenAFileChanged(t *testing.T) {
	for _, tc := range []struct {
		name          string
		unchanged     bool
		removeCompose bool
		stopped       bool
		absent        bool
		recreated     bool   // up replaces the container, as for a new image
		crashing      bool   // the runtime waits before it starts it again
		manual        bool   // only start starts it
		by            string // the command that finishes a failed install, when not install
		fail          string
	}{
		{name: "unchanged", unchanged: true},
		{name: "changed"},
		{name: "compose missing", removeCompose: true},
		{name: "stopped", stopped: true},
		{name: "container removed", absent: true},
		{name: "container recreated", recreated: true},
		{name: "retry failed up that recreates", recreated: true, fail: "up"},
		{name: "crashing", crashing: true},
		{name: "start after failed up", fail: "up", by: "start"},
		{name: "restart after failed up", fail: "up", by: "restart"},
		{name: "manual", manual: true},
		{name: "manual and stopped", manual: true, stopped: true, by: "start"},
		{name: "retry failed restart", fail: "restart"},
		{name: "retry failed up", fail: "up"},
		{name: "retry failed state query", fail: "ps"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "dns")
			extra := ""
			if tc.manual {
				extra = "start: manual\nrestart: on-failure\n"
			}
			b := buildRestartBundle(t, dir, true, extra)
			fake := filepath.Join(t.TempDir(), "compose")
			write := func(path, body string, mode os.FileMode) {
				t.Helper()
				if err := os.WriteFile(path, []byte(body), mode); err != nil {
					t.Fatal(err)
				}
			}
			read := func(path string) string {
				t.Helper()
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				return string(data)
			}
			write(fake, `#!/bin/sh
set -eu
dir=$2
shift 4
echo "$*" >> "$dir/calls"
[ ! -f "$dir/fail-$1" ] || exit 1
case $1 in
ps) if [ -f "$dir/container" ]; then cat "$dir/container"; fi ;;
up)
	if [ -f "$dir/recreate" ]; then
		rm "$dir/recreate" "$dir/running"
		echo new-id > "$dir/container"
	fi
	if [ ! -f "$dir/running" ]; then
		cp "$dir/conf/dns.conf" "$dir/active.conf"
		[ -f "$dir/container" ] || echo container-id > "$dir/container"
		echo start >> "$dir/starts"
		echo $(wc -l < "$dir/starts") > "$dir/running"
	fi
	;;
stop) rm -f "$dir/running" ;;
restart)
	rm -f "$dir/crashing"
	cp "$dir/conf/dns.conf" "$dir/active.conf"
	echo start >> "$dir/starts"
	echo $(wc -l < "$dir/starts") > "$dir/running"
	;;
*) exit 2 ;;
esac
`, 0o755)
			bin := t.TempDir()
			write(filepath.Join(bin, "docker"), `#!/bin/sh
case "$*" in *State.Status*)
	if [ -f '`+dir+`/crashing' ]; then echo restarting 1 1/0
	elif [ -f '`+dir+`/running' ]; then echo running 0 0/$(cat '`+dir+`/running'); else echo exited 1 0/0; fi
	exit ;;
esac
exec '`+fakeDocker(t)+`/docker' "$@"
`, 0o755)
			run := func(command string, wantFailure bool) string {
				t.Helper()
				os.Remove(filepath.Join(dir, "calls"))
				cmd := exec.Command("sh", filepath.Join(b, "ctl"), command)
				cmd.Env = append(os.Environ(), "COMPOSE="+fake, "PATH="+bin+":"+os.Getenv("PATH"))
				out, err := cmd.CombinedOutput()
				if (err != nil) != wantFailure {
					t.Fatalf("%s: %v (want failure %t)\n%s", command, err, wantFailure, out)
				}
				return read(filepath.Join(dir, "calls"))
			}
			install := func(wantFailure bool) string { t.Helper(); return run("install", wantFailure) }
			if tc.manual {
				install(false)
				run("start", false)
			} else if got := install(false); !strings.Contains(got, "up -d") || strings.Contains(got, "restart") {
				t.Fatalf("first install: %s", got)
			}
			want := "zone a\n"
			if !tc.unchanged {
				want = "zone b\n"
				write(filepath.Join(b, "files", "dns.conf"), want, 0o644)
			}
			for path, remove := range map[string]bool{
				"compose.yaml": tc.removeCompose,
				"running":      tc.stopped || tc.absent,
				"container":    tc.absent,
			} {
				if remove {
					if err := os.Remove(filepath.Join(dir, path)); err != nil {
						t.Fatal(err)
					}
				}
			}
			if tc.crashing {
				write(filepath.Join(dir, "crashing"), "", 0o600)
			}
			if tc.recreated {
				write(filepath.Join(dir, "recreate"), "", 0o600)
			}
			if tc.fail != "" {
				flag := filepath.Join(dir, "fail-"+tc.fail)
				write(flag, "", 0o600)
				install(true)
				if err := os.Remove(flag); err != nil {
					t.Fatal(err)
				}
			}
			if tc.manual && tc.stopped {
				if got := install(false); strings.Contains(got, "up -d") {
					t.Errorf("install starts what only start may: %s", got)
				}
			}
			got := run(cmp.Or(tc.by, "install"), false)
			wantRestart := !tc.unchanged && !tc.absent && !tc.recreated && !tc.stopped && tc.by != "restart"
			if strings.Contains(got, "restart srv.example-dns") != wantRestart {
				t.Errorf("want restart %t, calls:\n%s", wantRestart, got)
			}
			if got := read(filepath.Join(dir, "active.conf")); got != want {
				t.Errorf("running configuration = %q, want %q", got, want)
			}
			if got := install(false); strings.Contains(got, "restart") {
				t.Errorf("unchanged install restarted after success: %s", got)
			}
		})
	}
}

func TestCompose_CheckPullsAsTheContainerDoes(t *testing.T) {
	m, err := bundle.Read(writeDockerExport(t))
	if err != nil {
		t.Fatal(err)
	}
	m.Container.Check = []string{"example", "check"}
	for name, render := range map[string]func() ([]byte, error){
		"compose":       func() ([]byte, error) { return Compose(m) },
		"check compose": func() ([]byte, error) { return CheckCompose(m, "/srv/docker/app/.stage") },
	} {
		out, err := render()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !strings.Contains(string(out), "pull_policy: never") {
			t.Errorf("%s lacks the pull policy:\n%s", name, out)
		}
	}
}

// Only the network that asks for IPv6 gets it, not the container's others.
func TestComposeNetworksIPv6(t *testing.T) {
	joins, _ := composeNetworks(bundle.Manifest{
		Networks:    []bundle.Network{{Name: "apps", Subnet: "172.29.0.0/24"}},
		Memberships: []bundle.Membership{{Network: "home", IP: "10.0.0.21", MAC: "02:00:00:00:00:21", IPv6: true}},
	})
	want := map[string]string{"com.docker.network.endpoint.sysctls": "net.ipv6.conf.IFNAME.disable_ipv6=0,net.ipv6.conf.IFNAME.accept_ra=1,net.ipv6.conf.IFNAME.accept_ra_rt_info_max_plen=64"}
	if got := joins["home"].(map[string]any)["driver_opts"]; !reflect.DeepEqual(got, want) {
		t.Errorf("driver_opts of home = %v, want %v", got, want)
	}
	if got := joins["apps"].(map[string]any)["driver_opts"]; got != nil {
		t.Errorf("driver_opts of apps = %v, want none", got)
	}
}
