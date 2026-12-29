package deploy

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
	"gopkg.in/yaml.v3"
)

// How the runtime keeps containers apart is asked before anything changes, and what
// the instance cannot run with stops the command.
func TestConfinePreflight(t *testing.T) {
	const member = "memberships:\n  - {network: home, subnet: 10.0.0.0/24, gateway: 10.0.0.254, parent: lan0, ip: 10.0.0.21, mac: \"02:00:00:00:00:21\"}\n"
	const outside = "    - {source: OUTSIDE, target: /outside}\n    - {source: OUTSIDE, target: /read, ro: true}\n    - {source: /nonexistent/example, target: /gone}\n"
	for _, tc := range []struct {
		name, security, manifest string
		allowed                  string // the accesses the policy allows
		want                     string // "" when it goes on
	}{
		{"an account", "name=rootless", "  user: \"1001:1001\"\n", "", "do not mean the machine's: account (1001:1001)."},
		{"an account of mapped users", "name=userns", "  user: \"1001:1001\"\n", "", "account (1001:1001)"},
		{"no numbers", "name=rootless", "", "", ""},
		{"a plain runtime", "name=seccomp,profile=builtin", "  user: \"1001:1001\"\n" + outside, "", ""},
		{"a network", "name=rootless", member, "", "is rootless, and cannot put a container on a network of the machine: home."},
		{"the machine's network", "name=rootless", "network_of: node\n", "", "is rootless, and cannot give a container the machine's own network."},
		{"a program of the machine", "name=rootless", "node_gateway: 172.29.0.1\n", "", "does not reach the machine's own programs at 172.29.0.1."},
		{"a program of the machine on a plain runtime", "name=seccomp,profile=builtin", "node_gateway: 172.29.0.1\n", "", ""},
		{"the machine's network on a plain runtime", "name=seccomp,profile=builtin", "network_of: node\n", "", ""},
		{"mounts it may use", "name=selinux", outside, "read write", ""},
		{"a mount it may only read", "name=selinux", outside, "read", "SELinux keeps containers from this mount (write, label u:r:var_t:s0): host path "},
		{"the service says it itself", "name=selinux", outside + "  privileges: {security_opt: [label=disable]}\n", "", ""},
	} {
		dir, bin, outsideDir := filepath.Join(t.TempDir(), "app"), t.TempDir(), filepath.Join(t.TempDir(), "a.b+c")
		if err := os.Mkdir(outsideDir, 0o700); err != nil {
			t.Fatal(err)
		}
		b := buildChangesBundle(t, dir, "", "")
		m, err := bundle.Read(b)
		if err != nil {
			t.Fatal(err)
		}
		extra, mounts, _ := strings.Cut(strings.ReplaceAll(tc.manifest, "OUTSIDE", outsideDir), "    - ")
		text := changesManifest(dir, "")
		if mounts != "" {
			text = strings.Replace(text, "  setup:", "    - "+mounts+"  setup:", 1)
		}
		if m, err = bundle.Parse([]byte(text + extra)); err != nil {
			t.Fatal(tc.name, err)
		}
		ctl, err := renderDockerCtl(m, "rhumb", "rhumb")
		if err != nil {
			t.Fatal(err)
		}
		policy := t.TempDir()
		writeGoldenInput(t, filepath.Join(policy, "config"), []byte("SELINUX=enforcing\nSELINUXTYPE=example\n"), 0o600)
		if err := os.MkdirAll(filepath.Join(policy, "example/contexts"), 0o700); err != nil {
			t.Fatal(err)
		}
		writeGoldenInput(t, filepath.Join(policy, "example/contexts/lxc_contexts"), []byte("process = \"u:r:box_t:s0\"\nfile = \"u:object_r:box_file_t:s0\"\n"), 0o600)
		writeGoldenInput(t, filepath.Join(b, "ctl"), []byte(strings.ReplaceAll(string(ctl), "/etc/selinux", policy)), 0o755)
		for name, body := range map[string]string{
			"docker":               dockerRuns + "[ \"$1\" != info ] || { echo '" + tc.security + "'; exit; }\ncase $1 in version) echo 99.0.0 ;; network) echo 172.29.0.0/24 ;; esac\nexit 0\n",
			"stat":                 "#!/bin/sh\n[ \"$2 $3\" = '-c %C' ] || exec " + real("stat") + " \"$@\"\necho u:r:var_t:s0\n",
			"selinux_check_access": "#!/bin/sh\n[ \"$1 $2 $3\" = 'u:r:box_t:s0 u:r:var_t:s0 dir' ] || exit 1\ncase ' " + tc.allowed + " ' in *\" $4 \"*) ;; *) exit 1 ;; esac\n",
		} {
			writeGoldenInput(t, filepath.Join(bin, name), []byte(body), 0o755)
		}
		env := []string{"COMPOSE=" + fakeCompose(t, filepath.Dir(dir)), "PATH=" + bin + ":" + os.Getenv("PATH")}
		out, err := runShell(t, "set -eu\n"+strings.ReplaceAll(confineShellOf(t, string(ctl)), "/etc/selinux", policy)+"\nconfine_preflight\n", env)
		if (err == nil) != (tc.want == "") || !strings.Contains(out, tc.want) {
			t.Errorf("%s: %v, want %q\n%s", tc.name, err, tc.want, out)
		}
		if tc.allowed == "read" && !strings.Contains(out, `/a\.b\+c(/.*)?'`+"\n") {
			t.Errorf("%s: it does not say what to do\n%s", tc.name, out)
		}
		if tc.want != "" && len(m.Memberships) == 0 {
			for _, verb := range []string{"install", "start"} {
				if out, err := ctlRun(t, b, env, verb, "--yes", "--accept-external-storage"); err == nil || !strings.Contains(out, tc.want) || exists(dir) {
					t.Errorf("%s: %s: %v\n%s", tc.name, verb, err, out)
				}
			}
		}
	}
}

// confineShellOf is the part of a ctl that asks how containers are kept apart.
func confineShellOf(t *testing.T, ctl string) string {
	t.Helper()
	questions := strings.Join(regexp.MustCompile(`(?m)^(runtime_security|own_kernel)\(\).*$`).FindAllString(ctl, -1), "\n")
	_, rest, ok := strings.Cut(ctl, "limits_preflight() {")
	_, rest, _ = strings.Cut(rest, "\n}\n")
	shell, _, end := strings.Cut(rest, "\n# A container network")
	if questions == "" || !ok || !end {
		t.Fatal("ctl does not ask how the runtime keeps containers apart")
	}
	return questions + "\n" + shell
}

// What a virtual machine between a container and its machine does not pass on is
// refused there, though the node does not say what its machine is.
func TestConfinePreflight_VirtualMachine(t *testing.T) {
	for extra, want := range map[string]string{
		", propagation: rshared": "propagation of the mount at container path /etc/app",
		", owner: \"1883:1883\"": "owner of the mount at container path /etc/app",
		"":                       "",
	} {
		m, err := bundle.Parse([]byte(changesManifest("/srv/app", extra)))
		if err != nil {
			t.Fatal(err)
		}
		ctl, err := renderDockerCtl(m, "rhumb", "rhumb")
		if err != nil {
			t.Fatal(err)
		}
		for system, want := range map[string]string{"Linux": "", "Darwin": want} {
			out, err := runShell(t, "set -eu\nuname() { echo "+system+"; }\ndocker() { echo name=seccomp; }\n"+confineShellOf(t, string(ctl))+"\nconfine_preflight\n", nil)
			if (err == nil) != (want == "") || !strings.Contains(out, want) {
				t.Errorf("%q on %s: %v, want %q\n%s", extra, system, err, want, out)
			}
		}
	}
}

// A volume keeps its propagation beside the label of the instance's own files, and
// the check is confined as the container is.
func TestCompose_BindOptionsAndLabels(t *testing.T) {
	text := strings.Replace(strings.ReplaceAll(checkManifest, "DIR/", "DIR/mnt/"), "{read_only: true}", "{read_only: true, security_opt: [label=disable, seccomp=unconfined]}", 1)
	text = strings.Replace(text, "    - {source: /media", "    - {source: DIR/mnt/shared, target: /shared, propagation: rshared}\n    - {source: /media", 1)
	m, err := bundle.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	compose, err := Compose(m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(compose), "propagation: rshared\n          selinux: z\n") {
		t.Errorf("the volume lost an option\n%s", compose)
	}
	check, err := CheckCompose(m, "DIR/.rhumb-next")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(check), "security_opt:\n      - label=disable\n      - no-new-privileges:true\n    volumes") || strings.Contains(string(check), "read_only: true\n    security") {
		t.Errorf("the check is not confined as the container\n%s", check)
	}
}

// The instance's own files are labelled for containers, in the check too, and what is
// outside the instance never is.
func TestCompose_SharedLabel(t *testing.T) {
	m, err := bundle.Parse([]byte(strings.ReplaceAll(checkManifest, "DIR/", "DIR/mnt/")))
	if err != nil {
		t.Fatal(err)
	}
	for name, render := range map[string]func() ([]byte, error){
		"compose": func() ([]byte, error) { return Compose(m) },
		"check":   func() ([]byte, error) { return CheckCompose(m, "DIR/.rhumb-next") },
	} {
		out, err := render()
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Services map[string]struct {
				Volumes []struct {
					Type, Target string
					Bind         struct{ SELinux string }
				}
			}
		}
		if err := yaml.Unmarshal(out, &doc); err != nil {
			t.Fatal(err)
		}
		for _, svc := range doc.Services {
			for _, v := range svc.Volumes {
				own := v.Type == "bind" && v.Target != "/media"
				if (v.Bind.SELinux == "z") != own {
					t.Errorf("%s: %+v\n%s", name, v, out)
				}
			}
		}
	}
}

// A running container goes on reading what an install replaces.
func TestConfineFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "app")
	manifest := strings.NewReplacer(dir+"/conf, target", dir+"/mnt/conf, target", "place: conf/a", "place: mnt/conf/a", "place: conf/b", "place: "+dir+"/mnt/conf/b").Replace(changesManifest(dir, ""))
	m, err := bundle.Parse([]byte(manifest))
	if err != nil {
		t.Fatal(err)
	}
	ctl, err := renderDockerCtl(m, "rhumb", "rhumb")
	if err != nil {
		t.Fatal(err)
	}
	for security, want := range map[string]string{
		"name=selinux": "--reference=" + dir + "/mnt/conf " + dir + "/mnt/conf/a.conf\n--reference=" + dir + "/mnt/conf " + dir + "/mnt/conf/b.conf\n",
		"name=seccomp": "",
	} {
		out, err := runShell(t, "set -eu\nchcon() { echo \"$*\"; }\nstat() { echo $3; }\ndocker() { echo "+security+"; }\n"+confineShellOf(t, string(ctl))+"\nconfine_preflight\nconfine_files\n", nil)
		if err != nil || out != want {
			t.Errorf("%s: %v, %q", security, err, out)
		}
	}
	out, err := runShell(t, "set -eu\ndocker() { echo no permission >&2; return 1; }\n"+confineShellOf(t, string(ctl))+"\nconfine_preflight\n", nil)
	if err == nil || !strings.HasPrefix(out, "no permission\n") || !strings.Contains(out, "does not say how it keeps containers apart") {
		t.Errorf("a runtime that does not answer: %v, %q", err, out)
	}
	for name, tc := range map[string]struct{ stat, want string }{
		"one label for all of a filesystem": {"echo same", "STARTED\n"},
		"a file that takes no label":        {"echo $3", "SELinux: host path " + dir + "/mnt/conf/a.conf has no label for containers yet"},
	} {
		out, err := runShell(t, "set -eu\nchcon() { return 1; }\nstat() { "+tc.stat+"; }\ndocker() { echo name=selinux; }\n"+confineShellOf(t, string(ctl))+"\nconfine_preflight\nconfine_files\necho STARTED\n", nil)
		if err != nil || !strings.HasPrefix(out, tc.want) || !strings.HasSuffix(out, "STARTED\n") {
			t.Errorf("%s: %v, %q", name, err, out)
		}
	}
	if !strings.Contains(string(ctl), "\n\tinstall_files\n\tconfine_files\n") {
		t.Error("install does not label what it placed")
	}
}
