package deploy

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
)

// writeHostExport writes a linux host export of service example-web on node
// host-a, with dir written into its manifest when dir is not empty.
func writeHostExport(t *testing.T, dir string) string {
	t.Helper()
	src := t.TempDir()
	man := "schema: 1\nnode: host-a\ninstance: app-01\nservice: example-web\nruntime: host\nplatform: linux/amd64\n"
	if dir != "" {
		man += "dir: " + dir + "\n"
	}
	if err := os.WriteFile(filepath.Join(src, bundle.ManifestFile), []byte(man), 0o600); err != nil {
		t.Fatal(err)
	}
	return src
}

func buildCtl(t *testing.T, src string, opt Options) string {
	t.Helper()
	opt.Binary = "/bin/sh"
	dst := filepath.Join(t.TempDir(), "b")
	if err := Build(src, dst, opt); err != nil {
		t.Fatal(err)
	}
	ctl, err := os.ReadFile(filepath.Join(dst, "ctl"))
	if err != nil {
		t.Fatal(err)
	}
	return string(ctl)
}

// A bundle runs from the directory its manifest names, and in no other when its
// service manager is not one that runs it where it is unpacked.
func TestBuild_Dir(t *testing.T) {
	if ctl := buildCtl(t, defined(t, writeHostExport(t, "/opt/example/app"), testDefs), Options{}); !strings.Contains(ctl, "\nDIR='/opt/example/app'\n") {
		t.Error("ctl does not take the manifest's directory")
	}
	m, err := bundle.Read(defined(t, writeHostExport(t, "/opt/example/app"), testDefs))
	if err != nil {
		t.Fatal(err)
	}
	m.Dir = ""
	if err := Describe(m, Options{}).Err; err == nil || !strings.Contains(err.Error(), "write dirs.host on node host-a, or dir in its deploy") {
		t.Errorf("systemd: %v", err)
	}
	if d := Describe(m, Options{Platform: "darwin/arm64"}); d.Err != nil || !strings.Contains(strings.Join(d.Plan, "\n"), "Runs from where the bundle is unpacked") {
		t.Errorf("launchd: %v, %v", d.Err, d.Plan)
	}
}

// Whoever ctl link serves may run the programs and nothing more, and only where a
// service offers some.
func TestBuild_ModesOfExposedPrograms(t *testing.T) {
	c := goldenCase{service: "example-apt", platform: "linux/amd64"}
	for expose, modes := range map[string][]string{"": {"0710", "0750"}, "example": {"0711", "0755"}} {
		src := defined(t, goldenSrc(t, c), goldenDefs(t))
		m, err := bundle.Read(src)
		if err != nil {
			t.Fatal(err)
		}
		m.Host.Expose = slices.DeleteFunc([]string{expose}, func(s string) bool { return s == "" })
		data, err := bundle.Encode(m)
		if err != nil {
			t.Fatal(err)
		}
		writeGoldenInput(t, filepath.Join(src, bundle.ManifestFile), data, 0o600)
		dst := filepath.Join(t.TempDir(), "b")
		if err := Build(src, dst, goldenOptions(c)); err != nil {
			t.Fatal(err)
		}
		ctl := readString(t, filepath.Join(dst, "ctl"))
		if strings.Count(ctl, "-m "+modes[0]) != 3 || !strings.Contains(ctl, "-m "+modes[1]+" -o root") || !strings.Contains(ctl, `chmod `+modes[1]+` "$tmp"`) || !strings.Contains(ctl, `chmod `+modes[1]+` "$TARGET"`) || !strings.Contains(ctl, `chmod go-rwx "$tmp"`) {
			t.Errorf("%q: want %v", expose, modes)
		}
	}
}

// linkedBundle builds a login agent that offers a command, for home.
func linkedBundle(t *testing.T, dst, dir, commands string) {
	t.Helper()
	c := goldenCase{service: "example-path", platform: "darwin/arm64"}
	src := defined(t, goldenSrc(t, c), goldenDefs(t))
	m, err := bundle.Read(src)
	if err != nil {
		t.Fatal(err)
	}
	m.Dir, m.Commands, m.Host.Expose = dir, commands, []string{"example"}
	m.Host.Binary.Path, m.Host.Command = "/bin/sh", []string{"/bin/sh"}
	data, err := bundle.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, filepath.Join(src, bundle.ManifestFile), data, 0o600)
	if err := Build(src, dst, goldenOptions(c)); err != nil {
		t.Fatal(err)
	}
}

// A command linked before the node's file said another directory is taken off with the
// others.
func TestUnlink_FormerDirectory(t *testing.T) {
	home := testHome(t)
	dir := filepath.Join(home, "apps", "example")
	first, second := filepath.Join(home, ".local/bin/example"), filepath.Join(home, "bin/example")
	for i, commands := range []string{"", "~/bin"} {
		dst := filepath.Join(t.TempDir(), "b")
		linkedBundle(t, dst, dir, commands)
		run := ctlIn(t, dst, home)
		run("install", true)
		run("link", true)
		if !exists(first) || exists(second) != (i == 1) {
			t.Fatalf("%q: not linked", commands)
		}
		// Others may enter the directory, and it names homes.
		if info, err := os.Stat(filepath.Join(dir, ".rhumb-links")); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("the list of links: %v, %v", info, err)
		}
	}
	ctlIn(t, dir, home)("unlink", true)
	if exists(first) || exists(second) || exists(filepath.Join(dir, ".rhumb-links")) {
		t.Error("a command is left")
	}
}

// An instance installed elsewhere is not started anew without its data.
func TestInstall_InAnotherDirectory(t *testing.T) {
	home := testHome(t)
	old, dst := filepath.Join(t.TempDir(), "b"), filepath.Join(t.TempDir(), "b")
	linkedBundle(t, old, "", "")
	ctlIn(t, old, home)("install", true)
	dir := filepath.Join(home, "apps", "example")
	linkedBundle(t, dst, dir, "")
	out, err := ctlRun(t, dst, []string{"HOME=" + home}, "install", "--yes")
	real, evalErr := filepath.EvalSymlinks(old)
	if evalErr != nil {
		t.Fatal(evalErr)
	}
	if err == nil || !strings.Contains(out, "is installed in "+real+", and this bundle installs it in "+dir) || !strings.Contains(out, "uninstall in the old directory, without --purge") || exists(dir) {
		t.Errorf("%v\n%s", err, out)
	}
}

// A program chosen for one platform is not built for another.
func TestBuild_ProgramOfAnotherPlatform(t *testing.T) {
	m, err := bundle.Read(defined(t, writeHostExport(t, "/opt/example/app"), testDefs))
	if err != nil {
		t.Fatal(err)
	}
	m.Host.Platform = "linux/amd64"
	if err := Describe(m, Options{}).Err; err != nil {
		t.Error(err)
	}
	if err := Describe(m, Options{Platform: "darwin/arm64"}).Err; err == nil || !strings.Contains(err.Error(), "write platform: darwin/arm64 in the file of node host-a") {
		t.Errorf("another platform: %v", err)
	}
}

// ctl link puts commands where the node says.
func TestLink_Commands(t *testing.T) {
	for _, tc := range []struct{ commands, platform, want string }{
		{"", "linux/amd64", `SHIMS="$SHIM_HOME/"'.local/bin'`},
		{"~/bin", "darwin/arm64", `SHIMS="$SHIM_HOME/"'bin'`},
		{"/opt/example/bin", "darwin/arm64", "SHIMS='/opt/example/bin'"},
		{"/opt/example/bin", "linux/amd64", "SHIMS='/opt/example/bin'\nSHIM_OWNER=root SHIM_GROUP=root\n"},
	} {
		c := goldenCase{service: "example-path", platform: tc.platform}
		m, err := bundle.Read(defined(t, goldenSrc(t, c), goldenDefs(t)))
		if err != nil {
			t.Fatal(err)
		}
		m.Commands, m.Host.Expose = tc.commands, []string{"example"}
		if d := Describe(m, goldenOptions(c)); !slices.Contains(d.Plan, "Optional link: "+cmp.Or(tc.commands, "~/.local/bin")+"/example") {
			t.Errorf("%q: %v", tc.commands, d.Plan)
		}
		src := goldenSrc(t, c)
		data, err := bundle.Encode(m)
		if err != nil {
			t.Fatal(err)
		}
		writeGoldenInput(t, filepath.Join(src, bundle.ManifestFile), data, 0o600)
		dst := filepath.Join(t.TempDir(), "b")
		if err := Build(src, dst, goldenOptions(c)); err != nil {
			t.Fatal(err)
		}
		if ctl := readString(t, filepath.Join(dst, "ctl")); !strings.Contains(ctl, tc.want) {
			t.Errorf("%q on %s: ctl lacks %s", tc.commands, tc.platform, tc.want)
		}
	}
}

func TestBuild_LabelPrefix(t *testing.T) {
	ctl := buildCtl(t, defined(t, writeHostExport(t, "/srv/example/app"), testDefs), Options{LabelPrefix: "example"})
	for _, want := range []string{"LABEL=example.host-a.app-01\n", `UNIT="/etc/systemd/system/$LABEL.service"`} {
		if !strings.Contains(ctl, want) {
			t.Errorf("ctl lacks %q", want)
		}
	}
	if strings.Contains(ctl, "LABEL=rhumb.") {
		t.Error("ctl still carries the default prefix")
	}
	err := Build(defined(t, writeHostExport(t, ""), testDefs), filepath.Join(t.TempDir(), "b"), Options{Binary: "/bin/sh", LabelPrefix: "a b"})
	if err == nil || !strings.Contains(err.Error(), "label prefix") {
		t.Fatalf("a prefix with a space: got %v", err)
	}
}

func TestLeftovers_LabelPrefix(t *testing.T) {
	home := t.TempDir()
	agents := filepath.Join(home, "Library", "LaunchAgents")
	os.MkdirAll(agents, 0o755)
	gone := filepath.Join(t.TempDir(), "gone")
	for _, label := range []string{"example.host-a.app-01", "rhumb.host-a.app-02"} {
		os.WriteFile(filepath.Join(agents, label+".plist"), []byte("<key>RhumbBundle</key><string>"+gone+"</string>"), 0o644)
	}
	for prefix, want := range map[string]string{"example": "example.host-a.app-01", "": "rhumb.host-a.app-02"} {
		got, err := Scan{Root: t.TempDir(), Home: home, LabelPrefix: prefix, Tool: ""}.Leftovers()
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].Label != want {
			t.Errorf("Leftovers(%q) = %v, want only %s", prefix, got, want)
		}
	}
}

// Relabel replaces the same instance built under another prefix, and only
// that: another instance, or a macOS bundle, is still refused.
func TestBuild_Relabel(t *testing.T) {
	build := func(dst, platform string, opt Options) error {
		src := writeHostExport(t, "")
		man, _ := os.ReadFile(filepath.Join(src, bundle.ManifestFile))
		os.WriteFile(filepath.Join(src, bundle.ManifestFile), []byte(strings.Replace(string(man), "linux/amd64", platform, 1)), 0o600)
		defs := t.TempDir()
		os.WriteFile(filepath.Join(defs, "example-web.yaml"), []byte("binary:\n  name: example-web\n  path: /opt/example/bin/example-web\ncommand: [example-web]\n"), 0o644)
		opt.Binary = "/bin/sh"
		src = defined(t, src, defs)
		if platform == "linux/amd64" {
			installedIn(t, src, "/srv/example")
		}
		return Build(src, dst, opt)
	}
	for _, tc := range []struct {
		name, platform, old string
		relabel             bool
		ok                  bool
	}{
		{"without relabel", "linux/amd64", "rhumb.host-a.app-01", false, false},
		{"same instance", "linux/amd64", "rhumb.host-a.app-01", true, true},
		{"another instance", "linux/amd64", "rhumb.host-a.app-02", true, false},
		{"macOS", "darwin/arm64", "rhumb.host-a.app-01", true, false},
	} {
		dst := t.TempDir()
		os.WriteFile(filepath.Join(dst, "ctl"), []byte("#!/bin/sh\nLABEL="+tc.old+"\n"), 0o755)
		err := build(dst, tc.platform, Options{LabelPrefix: "example", Relabel: tc.relabel})
		if tc.ok != (err == nil) {
			t.Errorf("%s: err = %v", tc.name, err)
		}
		if !tc.ok && (err == nil || !strings.Contains(err.Error(), "another bundle")) {
			t.Errorf("%s: err = %v, want another bundle", tc.name, err)
		}
	}
}

func TestBuild_Tool(t *testing.T) {
	for _, platform := range []string{"linux/amd64", "darwin/arm64"} {
		t.Run(platform, func(t *testing.T) {
			src := writeHostExport(t, "/srv/example/app")
			defs := t.TempDir()
			if err := os.WriteFile(filepath.Join(defs, "example-web.yaml"), []byte("binary:\n  name: example-web\n  path: /opt/example/bin/example-web\ncommand: [example-web]\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			defaults := buildCtl(t, defined(t, src, defs), Options{Platform: platform})
			explicit := buildCtl(t, defined(t, src, defs), Options{Platform: platform, Tool: "rhumb"})
			if defaults != explicit {
				t.Fatal("empty tool changed default output")
			}
			if !strings.Contains(defaults, "written by rhumb deploy.") || !strings.Contains(defaults, `MARK="# rhumb-bundle: $DIR"`) {
				t.Fatal("historical default changed")
			}
			ctl := buildCtl(t, defined(t, src, defs), Options{Platform: platform, Tool: "example"})
			for _, want := range []string{"written by example.", `MARK="# example-bundle: $DIR"`} {
				if !strings.Contains(ctl, want) {
					t.Fatalf("ctl lacks %q", want)
				}
			}
			if platform == "darwin/arm64" && !strings.Contains(ctl, "<key>ExampleBundle</key>") {
				t.Fatal("plist uses wrong key")
			}
			if strings.Contains(ctl, "rhumb-bundle") || strings.Contains(ctl, "RhumbBundle") || strings.Contains(ctl, "written by rhumb") {
				t.Fatal("custom tool still contains default branding")
			}
		})
	}
	src := writeHostExport(t, "")
	man, _ := bundle.Read(src)
	man.Container = &bundle.Container{Dir: "/srv/example", Name: "app-01", Image: "example/app:1"}
	ctl, err := renderDockerCtl(man, "example", "example")
	if err != nil || !strings.Contains(string(ctl), "written by example.") {
		t.Fatalf("docker tool: %v", err)
	}
	for _, tool := range []string{"a b", "a\nb", "$(id)", "a.b"} {
		err := Build(defined(t, src, testDefs), filepath.Join(t.TempDir(), "b"), Options{Platform: "linux/amd64", Tool: tool})
		if err == nil || !strings.Contains(err.Error(), "tool") {
			t.Fatalf("tool %q: err = %v, want a tool error", tool, err)
		}
	}
}

func TestLeftovers_Tool(t *testing.T) {
	home := t.TempDir()
	agents := filepath.Join(home, "Library", "LaunchAgents")
	shims := filepath.Join(home, ".local", "bin")
	for _, dir := range []string{agents, shims} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	bundle := filepath.Join(t.TempDir(), "gone")
	for _, tool := range []string{"example", "rhumb", "other"} {
		label := "example.host-a." + tool
		if err := os.WriteFile(filepath.Join(agents, label+".plist"), []byte("<key>"+toolBundleKey(tool)+"</key><string>"+bundle+"</string>"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(shims, tool), []byte("#!/bin/sh\n# "+tool+"-bundle: "+bundle+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	got, err := Scan{Root: t.TempDir(), Home: home, LabelPrefix: "example", Tool: "example"}.Leftovers()
	if err != nil || len(got) != 2 {
		t.Fatalf("leftovers = %v, %v", got, err)
	}
	for _, l := range got {
		if l.Path != filepath.Join(shims, "example") && l.Path != filepath.Join(agents, "example.host-a.example.plist") {
			t.Fatal("gc recognized another tool")
		}
	}
	if _, err := (Scan{Root: t.TempDir(), Home: home, LabelPrefix: "example", Tool: "bad name"}).Leftovers(); err == nil {
		t.Fatal("gc accepted invalid tool")
	}
}

func TestCtl_ToolLinkAndUnlink(t *testing.T) {
	home, dst, defs := t.TempDir(), t.TempDir(), t.TempDir()
	var err error
	dst, err = filepath.EvalSymlinks(dst)
	if err != nil {
		t.Fatal(err)
	}
	src := writeHostExport(t, "")
	if err := os.WriteFile(filepath.Join(defs, "example-web.yaml"), []byte("binary:\n  name: example-web\n  path: /opt/example/bin/example-web\ncommand: [example-web]\nexpose: [demo]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Build(defined(t, src, defs), dst, Options{Platform: "darwin/arm64", Binary: "/bin/sh", Tool: "example", LabelPrefix: "example"}); err != nil {
		t.Fatal(err)
	}
	run := ctlIn(t, dst, home)
	run("link", true)
	shim := filepath.Join(home, ".local", "bin", "demo")
	data, err := os.ReadFile(shim)
	if err != nil || !strings.Contains(string(data), "# example-bundle: "+dst) {
		t.Fatal("link did not write custom marker")
	}
	run("unlink", true)
	if _, err := os.Stat(shim); !os.IsNotExist(err) {
		t.Fatal("unlink did not recognize new marker")
	}
	if err := os.WriteFile(shim, []byte("#!/bin/sh\n# rhumb-bundle: "+dst+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	run("unlink", true)
	if _, err := os.Stat(shim); err != nil {
		t.Fatal("unlink removed another tool's shim")
	}
	run("link", true)
	if err := os.WriteFile(shim, []byte("user edit"), 0o755); err != nil {
		t.Fatal(err)
	}
	run("unlink", false)
	if data, err := os.ReadFile(shim); err != nil || string(data) != "user edit" {
		t.Fatal("unlink replaced a modified shim", err)
	}
}
