package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/hostprogram"
	"github.com/d0u9/rhumb/internal/privilege"
	"gopkg.in/yaml.v3"
)

// These tests hold a bundle to what was declared: it carries a value as it was
// written, or refuses it.

func loadDefinition(t *testing.T, text string) error {
	t.Helper()
	dir := t.TempDir()
	writeGoldenInput(t, filepath.Join(dir, "example.yaml"), []byte(text), 0o600)
	return definition(t, "example", dir).Check()
}

func TestHostBundleNeedsItsNodesPlatform(t *testing.T) {
	src := defined(t, writeExport(t), testDefs)
	m, err := bundle.Read(src)
	if err != nil {
		t.Fatal(err)
	}
	opt := Options{Binary: "/bin/sh"}
	want := `node "laptop" does not say its platform`
	if err := Build(src, filepath.Join(t.TempDir(), "b"), opt); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("Build: %v", err)
	}
	if err := Describe(m, opt).Err; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("Describe: %v", err)
	}
	m.Platform, m.Dir = "linux/amd64", "/srv/rhumb/app"
	if d := Describe(m, opt); d.Platform != "linux/amd64" || d.Err != nil {
		t.Errorf("Describe with a platform: %+v", d)
	}
}

func TestServiceCommandsAreRefusedWhenTheyWouldNotRunAsWritten(t *testing.T) {
	const binary = "binary: {name: example, path: /usr/bin/example}\n"
	const command = "command: [/usr/bin/example]\n"
	for text, want := range map[string]string{
		`command: ["{bin}/example", "two\nlines"]`:                  `command: argument "two\nlines" is not one line`,
		command + "hooks: {start: [setup, up]}":                     `hooks.start: program "setup" is not a path`,
		command + "hooks: {stop: [./setup]}":                        `hooks.stop: program "./setup" is not a path`,
		command + "notice: [address]":                               `notice: program "address" is not a path`,
		command + "notice: ['{conf}/address', '$']":                 "",
		command + "hooks: {start: ['{bin}/up'], stop: [/bin/down]}": "",
	} {
		err := loadDefinition(t, binary+text+"\n")
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v, want %q", text, err, want)
		}
	}
}

func TestReleaseIsUnpackedOrRefused(t *testing.T) {
	for name, want := range map[string]struct{ archive, refused bool }{
		"example-{version}.tar.gz": {true, false}, "example.tgz": {true, false}, "example.txz": {true, false},
		"example.TBZ2": {true, false}, "example-{target}": {false, false}, "example-1.0": {false, false},
		"example.zip": {false, true}, "example.gz": {false, true}, "example.deb": {false, true},
	} {
		if got := (hostprogram.Release{URL: "https://example.test/" + name}).Archive(); got != want.archive {
			t.Errorf("%s: archive = %v", name, got)
		}
		err := loadDefinition(t, "binary:\n  name: example\n  release: {version: '1.0', url: 'https://example.test/"+name+"', targets: {linux/amd64: x}}\ncommand: ['{bin}/example']\n")
		if (err != nil) != want.refused {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// shellFunction is the text of one function of a ctl.
func shellFunction(t *testing.T, ctl, name string) string {
	t.Helper()
	_, rest, ok := strings.Cut(ctl, "\n"+name+"() {")
	if !ok {
		t.Fatalf("ctl has no %s", name)
	}
	end := "\n}\n"
	if first, _, _ := strings.Cut(rest, "\n"); strings.HasSuffix(first, "}") {
		end = "\n"
	}
	body, _, _ := strings.Cut(rest, end)
	return name + "() {" + body + end
}

// systemd expands $ in the arguments of a command, though not in the path of
// its program, and nowhere in Environment=.
func TestSystemdCommandKeepsDollars(t *testing.T) {
	defs := t.TempDir()
	writeGoldenInput(t, filepath.Join(defs, "example-client.yaml"), []byte(`binary: {name: example, path: "/opt/a$b/example"}
command: ["{bin}/example", "--password=a$B", "${HOME}", "100%", ""]
`), 0o600)
	dst := filepath.Join(t.TempDir(), "b")
	if err := Build(installedIn(t, defined(t, writeExport(t), defs), "/srv/rhumb"), dst, Options{Platform: "linux/amd64"}); err != nil {
		t.Fatal(err)
	}
	ctl := readString(t, filepath.Join(dst, "ctl"))
	script := "BIN='/opt/a$b'; ROOT=/r\n"
	for _, name := range []string{"unit_word", "exec_line", "command_line"} {
		script += shellFunction(t, ctl, name)
	}
	_, rest, _ := strings.Cut(ctl, "printf 'ExecStart='\n")
	line, _, _ := strings.Cut(rest, "\n\t\techo\n")
	out, err := exec.Command("sh", "-ec", script+line).CombinedOutput()
	if want := `"/opt/a$b/example" "--password=a$$B" "$${HOME}" "100%%" ""`; err != nil || string(out) != want {
		t.Errorf("ExecStart=%s, want %s (%v)", out, want, err)
	}
}

type composedService struct {
	Environment map[string]string
	Ports       []string
	Tmpfs       []string
	Command     []string
	Volumes     []struct{ Source, Target string }
}

func readComposed(t *testing.T, out []byte, err error) composedService {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	var doc struct{ Services map[string]composedService }
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	for _, svc := range doc.Services {
		return svc
	}
	t.Fatalf("no service: %s", out)
	return composedService{}
}

func TestComposeKeepsDollarsAndBracketsIPv6(t *testing.T) {
	m, err := bundle.Read(writeDockerExport(t))
	if err != nil {
		t.Fatal(err)
	}
	m.Container.Environment = map[string]string{"A$KEY": "a$B"}
	m.Container.Check = []string{"example", "$X"}
	m.Container.Mounts = append(m.Container.Mounts, bundle.Mount{Source: "/srv/a$b", Target: "/x$y"})
	m.Container.Privileges = &privilege.Container{Tmpfs: []string{"/t$z"}}
	m.Ports = []bundle.Port{{Name: "web", Port: 80, Transport: "tcp", Bind: []string{"2001:db8::1", "192.0.2.1"}}}
	out, err := Compose(m)
	svc := readComposed(t, out, err)
	if svc.Environment["A$KEY"] != "a$$B" || !slices.Equal(svc.Tmpfs, []string{"/t$$z"}) {
		t.Errorf("environment or privileges: %+v", svc)
	}
	if last := svc.Volumes[len(m.Container.Mounts)-1]; last.Source != "/srv/a$$b" || last.Target != "/x$$y" {
		t.Errorf("volume: %+v", last)
	}
	if want := []string{"[2001:db8::1]:80:80/tcp", "192.0.2.1:80:80/tcp"}; !slices.Equal(svc.Ports, want) {
		t.Errorf("ports %v, want %v", svc.Ports, want)
	}
	out, err = CheckCompose(m, "/srv/stage")
	if check := readComposed(t, out, err); !slices.Equal(check.Command, []string{"$$X"}) {
		t.Errorf("check command %v", check.Command)
	}
}

func TestContainerBundleRefusesWhatItCannotStart(t *testing.T) {
	src := writeDockerExport(t)
	m, err := bundle.Read(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ runtime, platform, device, want string }{
		{"podman", "", "lan0", "runtime podman: a container bundle runs on docker only"},
		{"docker", "darwin/arm64", "lan0", "network home: a container is a member of a network on a Linux machine only"},
		{"docker", "linux/amd64", "lan0.5", `network home: Docker cannot use the uplink device "lan0.5"`},
	} {
		changed := m
		changed.Runtime, changed.Platform = tc.runtime, tc.platform
		changed.Memberships = slices.Clone(m.Memberships)
		changed.Memberships[0].Parent = tc.device
		data, err := bundle.Encode(changed)
		if err != nil {
			t.Fatal(err)
		}
		writeGoldenInput(t, filepath.Join(src, bundle.ManifestFile), data, 0o600)
		if err := Describe(changed, Options{}).Err; err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Describe: %v, want %s", err, tc.want)
		}
		if err := Build(src, filepath.Join(t.TempDir(), "b"), Options{}); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Build: %v, want %s", err, tc.want)
		}
	}
}

func TestHostInstallAsksBeforeTakingOverAnotherInstance(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(home, ".fake-launchd"), 0700); err != nil {
		t.Fatal(err)
	}
	defs, dir := t.TempDir(), filepath.Join(home, "app")
	writeGoldenInput(t, filepath.Join(defs, "example-client.yaml"), []byte("binary: {name: app, path: /bin/echo}\ncommand: [/bin/echo]\n"), 0600)
	build := func(name string) string {
		src := writeExport(t)
		m, err := bundle.Read(src)
		if err != nil {
			t.Fatal(err)
		}
		m.Instance, m.Dir = name, dir
		data, err := bundle.Encode(m)
		if err != nil {
			t.Fatal(err)
		}
		writeGoldenInput(t, filepath.Join(src, bundle.ManifestFile), data, 0600)
		b := filepath.Join(home, name)
		if err := Build(defined(t, src, defs), b, Options{Platform: "darwin/arm64"}); err != nil {
			t.Fatal(err)
		}
		return b
	}
	env, installed := []string{"HOME=" + home}, filepath.Join(dir, "ctl")
	if log, err := ctlRun(t, build("first"), env, "install", "--yes"); err != nil {
		t.Fatal(err, log)
	}
	second, before := build("second"), readString(t, installed)
	// One launchd still has would go on running from the new one's files.
	if log, err := ctlRun(t, second, env, "install", "--accept-takeover"); err == nil || !strings.Contains(log, "still registered here. Run ./ctl uninstall in host directory "+dir+" first") {
		t.Fatalf("took over a registered instance: %v %s", err, log)
	}
	if log, err := ctlRun(t, dir, env, "uninstall", "--yes"); err != nil {
		t.Fatal(err, log)
	}
	log, err := ctlRun(t, second, env, "install", "--yes")
	if err == nil || !strings.Contains(log, "another instance: laptop/first") || !strings.Contains(log, "--accept-takeover") {
		t.Fatalf("took over: %v %s", err, log)
	}
	if readString(t, installed) != before {
		t.Fatal("a refused install changed the directory")
	}
	if log, err := ctlRun(t, second, env, "install", "--yes", "--accept-takeover"); err != nil {
		t.Fatal(err, log)
	}
	if !strings.Contains(readString(t, installed), "laptop/second") {
		t.Fatal("takeover did not install")
	}
}

func TestSystemdRegistered(t *testing.T) {
	root := t.TempDir()
	ctl := goldenBuild(t, goldenDefs(t), goldenCase{service: "example-path", platform: "linux/amd64"})
	script := strings.ReplaceAll(shellFunction(t, ctl, "registered"), unitRoot, root) + "registered rhumb.node-1.old && echo yes || echo no\n"
	ask := func() string {
		out, err := exec.Command("sh", "-ec", script).CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return string(out)
	}
	if got := ask(); got != "no\n" {
		t.Error("registered without a unit:", got)
	}
	for _, unit := range []string{"service", "timer"} {
		file := filepath.Join(root, "rhumb.node-1.old."+unit)
		writeGoldenInput(t, file, nil, 0600)
		if got := ask(); got != "yes\n" {
			t.Errorf("not registered with a %s: %s", unit, got)
		}
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
	}
}

// Containers of the other instance under the same service are replaced by
// compose; any other one would be left running.
func TestContainerRegistered(t *testing.T) {
	m, err := bundle.Read(writeDockerExport(t))
	if err != nil {
		t.Fatal(err)
	}
	ctl, err := renderDockerCtl(m, "rhumb", "rhumb")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	script := "DIR=" + shQuote(dir) + "\ncompose() { printf \"$SERVICES\"; }\n" + shellFunction(t, string(ctl), "registered") + "registered x && echo yes || echo no\n"
	ask := func(services string) string {
		cmd := exec.Command("sh", "-ec", script)
		cmd.Env = append(os.Environ(), "SERVICES="+services)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	if got := ask("old"); got != "no" {
		t.Error("registered without a compose file:", got)
	}
	writeGoldenInput(t, filepath.Join(dir, "compose.yaml"), nil, 0600)
	name := m.Container.Name
	for services, want := range map[string]string{"": "no", name + `\n`: "no", `old\n`: "yes", name + `\nold\n`: "yes"} {
		if got := ask(services); got != want {
			t.Errorf("services %q: %s, want %s", services, got, want)
		}
	}
}
