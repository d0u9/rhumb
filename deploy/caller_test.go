package deploy

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"text/template"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/privilege"
)

// callerRun runs tail after callerShell, with only the programs of a directory on
// PATH: the few it needs, and fakes of them.
func callerRun(t *testing.T, uid string, fakes map[string]string, env []string, tail string) string {
	t.Helper()
	var shell strings.Builder
	if err := template.Must(template.New("x").Parse(callerShell+`{{template "caller"}}`)).Execute(&shell, nil); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	writeGoldenInput(t, filepath.Join(bin, "id"), []byte("#!/bin/sh\ncase $* in -u) echo "+uid+" ;; *root) echo 0 ;; -u*) echo 1001 ;; -g*) echo 1002 ;; esac\n"), 0o755)
	for name, body := range fakes {
		writeGoldenInput(t, filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755)
	}
	for _, name := range []string{"sed", "sh", "printf"} {
		real, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(real, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("/bin/sh", "-c", "set -eu\n"+shell.String()+tail)
	cmd.Env = append(env, "PATH="+bin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return string(out)
}

func TestCaller(t *testing.T) {
	for _, tc := range []struct {
		name, uid string
		env       []string
		want      string
	}{
		{"sudo", "0", []string{"SUDO_USER=alice", "SUDO_UID=501", "SUDO_GID=20"}, "alice 501 20"},
		{"sudo that names no numbers", "0", []string{"SUDO_USER=alice"}, "alice 1001 1002"},
		{"doas", "0", []string{"DOAS_USER=bob"}, "bob 1001 1002"},
		{"root", "0", nil, "  "},
		{"root for root", "0", []string{"SUDO_USER=root", "SUDO_UID=0", "SUDO_GID=0"}, "  "},
		{"root through doas", "0", []string{"DOAS_USER=root"}, "  "},
		{"a user who became another", "1003", []string{"SUDO_USER=alice", "SUDO_UID=501"}, "  "},
	} {
		if got := callerRun(t, tc.uid, nil, tc.env, `printf %s "$CALLER $CALLER_UID $CALLER_GID"`); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// Without sudo, su runs the same words, whatever is in them.
func TestBecome(t *testing.T) {
	const tail = `become alice printf '<%s>' "a b" "it's" '$HOME' '' "two
lines
" '\'`
	const want = "<a b><it's><$HOME><><two\nlines\n><\\>"
	for name, fakes := range map[string]map[string]string{
		"sudo": {"sudo": `[ "$1 $2 $3 $4" = "-H -u alice --" ] || exit 9; shift 4; exec "$@"`},
		"su":   {"su": `[ "$1 $2 $3 $4" = "-s /bin/sh alice -c" ] && [ $# = 5 ] || exit 9; exec "$2" -c "$5"`},
	} {
		if got := callerRun(t, "0", fakes, nil, tail); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// A host program runs as the account its instance names, once the machine has that
// user as the node describes it, and never takes over the files of another.
func TestSystemdAccount(t *testing.T) {
	root := t.TempDir()
	src := goldenSrc(t, goldenCase{service: "example-apt", platform: "linux/amd64"})
	defined(t, src, goldenDefs(t))
	m, err := bundle.Read(src)
	if err != nil {
		t.Fatal(err)
	}
	m.Account, m.Accounts = "svc", map[string]bundle.Account{"svc": {UID: 1001, GID: 0, Group: "wheel"}}
	data, err := bundle.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, filepath.Join(src, bundle.ManifestFile), data, 0o600)
	dst := filepath.Join(t.TempDir(), "b")
	if err := Build(installedIn(t, src, root), dst, Options{Platform: "linux/amd64"}); err != nil {
		t.Fatal(err)
	}
	ctl := readString(t, filepath.Join(dst, "ctl"))
	if !strings.Contains(ctl, `install) as_root "$@"; check_account; `) {
		t.Error("install does not check the account")
	}
	prefix, _, _ := strings.Cut(ctl, "\n# check_label stops")
	probe := filepath.Join(dst, "probe")
	writeGoldenInput(t, probe, []byte(prefix+"\ncheck_account\necho \"$OWNER:$GROUP\"\n"), 0o700)
	for _, tc := range []struct{ name, id, group, former, want string }{
		{"as described", "echo 1001", "0", "", "svc:wheel\n"},
		{"installed as it", "echo 1001", "0", "1001:0", "svc:wheel\n"},
		{"no such user", "exit 1", "0", "", "this machine has no such user; create it with the uid 1001"},
		{"another uid", "echo 1007", "0", "", "it has the uid 1007 here, and the node's file says 1001"},
		{"left by an install that failed", "echo 1001", "0", "0:0", "svc:wheel\n"},
		{"in the group, and not its primary one", "case $1 in -g) echo 100 ;; *) echo 1001 ;; esac", "0", "", "its primary group has the gid 100 here, and the node's file says 0"},
		{"another gid", "echo 1001", "10", "", "the group wheel has the gid 10, and the node's file says 0"},
		{"no such group", "echo 1001", "", "", "has the gid of no group here"},
		{"installed as another", "echo 1001", "0", "1005:0", "-user 1005 -exec chown -h 1001:0"},
		{"installed with another group", "echo 1001", "0", "1001:7", "belongs to the uid 1001 and the gid 7, and svc has 1001 and 0"},
	} {
		if state := filepath.Join(root, "example-apt", "mnt", "var"); tc.former != "" {
			if err := os.MkdirAll(state, 0o700); err != nil {
				t.Fatal(err)
			}
		} else if err := os.RemoveAll(state); err != nil {
			t.Fatal(err)
		}
		bin := t.TempDir()
		former, _, _ := strings.Cut(tc.former, ":")
		if !strings.Contains(tc.id, "case") {
			tc.id = "case $1 in -g) echo 0 ;; *) " + tc.id + " ;; esac"
		}
		for name, body := range map[string]string{
			"id":     tc.id,
			"getent": fmt.Sprintf("[ -z '%[1]s' ] || echo 'wheel:x:%[1]s:'", tc.group),
			"stat":   "case $2 in %u:%g) echo '" + tc.former + "' ;; *) echo '" + former + "' ;; esac",
		} {
			writeGoldenInput(t, filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755)
		}
		cmd := exec.Command("sh", probe)
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		if fine := strings.HasPrefix(tc.want, "svc:"); (err == nil) != fine || !strings.Contains(string(out), tc.want) {
			t.Errorf("%s: %v, want %q\n%s", tc.name, err, tc.want, out)
		}
	}
	m.Accounts["svc"] = bundle.Account{}
	if err := Describe(m, Options{Platform: "linux/amd64"}).Err; err == nil || !strings.Contains(err.Error(), "superuser") {
		t.Errorf("root: %v", err)
	}
	m.Account = "other"
	if err := Describe(m, Options{Platform: "linux/amd64"}).Err; err == nil || !strings.Contains(err.Error(), "not among accounts") {
		t.Errorf("an unknown account: %v", err)
	}
}

// The commands link installs are for the person who has it run, not for the account.
func TestSystemdLinkOfAnAccount(t *testing.T) {
	src := defined(t, goldenSrc(t, goldenCase{service: "example-apt", platform: "linux/amd64"}), goldenDefs(t))
	m, err := bundle.Read(src)
	if err != nil {
		t.Fatal(err)
	}
	m.Account, m.Accounts = "svc", map[string]bundle.Account{"svc": {UID: 1001, GID: 1001, Group: "svc"}}
	data, err := bundle.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, filepath.Join(src, bundle.ManifestFile), data, 0o600)
	dst := filepath.Join(t.TempDir(), "b")
	if err := Build(src, dst, Options{Platform: "linux/amd64"}); err != nil {
		t.Fatal(err)
	}
	ctl := readString(t, filepath.Join(dst, "ctl"))
	prefix, _, _ := strings.Cut(ctl, "\nEXPOSE=")
	bin := t.TempDir()
	for name, body := range map[string]string{
		"id":     "case $* in -u) echo 0 ;; -gn*) echo staff ;; *) echo 1002 ;; esac",
		"getent": "echo \"$2:x:1:1::/home/$2:/bin/sh\"",
	} {
		writeGoldenInput(t, filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755)
	}
	probe := filepath.Join(dst, "probe")
	writeGoldenInput(t, probe, []byte(prefix+"\necho \"$OWNER $SHIM_OWNER $SHIM_GROUP $SHIMS\"\n"), 0o700)
	cmd := exec.Command("sh", probe)
	cmd.Env = append(os.Environ(), "SUDO_USER=bob", "SUDO_UID=1002", "SUDO_GID=1002", "PATH="+bin+":"+os.Getenv("PATH"))
	if out, err := cmd.CombinedOutput(); err != nil || string(out) != "svc bob staff /home/bob/.local/bin\n" {
		t.Errorf("%v, %q", err, out)
	}
	if !strings.Contains(ctl, `link) as_root "$@"; [ -n "$CALLER" ] || `) {
		t.Error("link goes on when nobody says whose commands they are")
	}
}

// systemd starts a program without a capability it does not know, so install asks.
func TestSystemdCapabilitiesPreflight(t *testing.T) {
	c := goldenCase{service: "example-capabilities", platform: "linux/amd64"}
	dst := filepath.Join(t.TempDir(), "b")
	if err := Build(defined(t, goldenSrc(t, c), goldenDefs(t)), dst, goldenOptions(c)); err != nil {
		t.Fatal(err)
	}
	ctl := readString(t, filepath.Join(dst, "ctl"))
	if !strings.Contains(ctl, "check_capabilities; limits_preflight") {
		t.Error("install does not ask for the capabilities")
	}
	shell := regexp.MustCompile(`(?ms)^check_capabilities\(\) \{.*?^\}\n`).FindString(ctl)
	for _, tc := range []struct {
		name, answer, want string
		fails              bool
	}{
		{"it has it", `printf 'NAME NUMBER\ncap_net_bind_service 10\n'`, "", false},
		{"it has another", `printf 'NAME NUMBER\ncap_net_bind_service_x 10\n'`, "this machine has no CAP_NET_BIND_SERVICE", true},
		{"it cannot tell", "exit 1", "does not say which capabilities it has", false},
	} {
		bin := t.TempDir()
		writeGoldenInput(t, filepath.Join(bin, "systemd-analyze"), []byte("#!/bin/sh\n"+tc.answer+"\n"), 0o755)
		out, err := runShell(t, "set -eu\n"+shell+"check_capabilities\n", []string{"PATH=" + bin + ":" + os.Getenv("PATH")})
		if (err != nil) != tc.fails || !strings.Contains(out, tc.want) || tc.want == "" && out != "" {
			t.Errorf("%s: %v, %q", tc.name, err, out)
		}
	}
}

func TestLaunchdAccount(t *testing.T) {
	me, err := exec.Command("id", "-un").Output()
	if err != nil {
		t.Fatal(err)
	}
	name, group := strings.TrimSpace(string(me)), strconv.Itoa(os.Getgid())
	for _, tc := range []struct{ account, gid, want string }{
		{name, group, ""},
		{"root", "0", "launchd runs an agent as the user who installs it"},
		{name, "9" + group, "its primary group has the gid " + group},
	} {
		uid := os.Getuid()
		if tc.account == "root" {
			uid = 0
		}
		var shell strings.Builder
		h := hostCtl{"M": bundle.Manifest{Account: tc.account, Accounts: map[string]bundle.Account{tc.account: {UID: uid}}}, "Account": tc.account}
		addAccount(h)
		gid, _ := strconv.Atoi(tc.gid)
		h["RunsAs"] = bundle.Account{UID: uid, GID: gid}
		_, body, _ := strings.Cut(ctlDarwin, `{{if .Account}}{{template "account" .}}`)
		body, _, _ = strings.Cut(body, "{{end}}")
		if err := template.Must(template.New("x").Parse(callerShell+`{{template "account" .}}`+body)).Execute(&shell, h); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command("sh", "-c", "set -eu\nOWNER=$(id -un)\n"+shell.String()+"check_account").CombinedOutput()
		if (err == nil) != (tc.want == "") || !strings.Contains(string(out), tc.want) {
			t.Errorf("%s: %v\n%s", tc.account, err, out)
		}
	}
}

// macOS lets any program listen on a low port, so its plan says that dropping the
// capability does not take that away.
func TestLaunchdKeepsLowPorts(t *testing.T) {
	c := goldenCase{service: "example-path", platform: "darwin/arm64"}
	m, err := bundle.Read(defined(t, goldenSrc(t, c), goldenDefs(t)))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		p    privilege.Privileges
		told bool
	}{
		{privilege.Privileges{}, false},
		{privilege.Privileges{Drop: privilege.Drop{"all"}}, true},
		{privilege.Privileges{Drop: privilege.Drop{lowPorts}}, true},
		{privilege.Privileges{Drop: privilege.Drop{"CAP_CHOWN"}}, false},
		{privilege.Privileges{Capabilities: []string{lowPorts}, Drop: privilege.Drop{"all"}}, false},
	} {
		m.Privileges = tc.p
		d := Describe(m, goldenOptions(c))
		if told := strings.Contains(strings.Join(d.Plan, "\n"), "Can still listen below 1024"); d.Err != nil || told != tc.told {
			t.Errorf("%+v: %v, %v", tc.p, d.Err, d.Plan)
		}
	}
}
