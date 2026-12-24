package deploy

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
)

// update rewrites the golden files from what the code writes now:
// go test ./deploy -run Golden -update. Review the diff before committing.
var update = flag.Bool("update", false, "rewrite the golden files")

func writeGoldenInput(t *testing.T, name string, data []byte, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(name, data, mode); err != nil {
		t.Fatal(err)
	}
}

// goldenDefs is the host definitions the golden tests build: those in
// testdata/services, plus one for each binary source they do not use.
func goldenDefs(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	entries, err := os.ReadDir(testDefs)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(testDefs, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		writeGoldenInput(t, filepath.Join(dir, e.Name()), data, 0o600)
	}
	writeGoldenInput(t, filepath.Join(dir, "example-apt.yaml"), []byte(`binary:
  name: example-apt
  package: main
packages:
  main:
    apt: {name: example-apt-pkg, version: "1.0"}
    dnf: {name: example-rpm, version: "1.0-1"}
command: ["{bin}/example-apt", "--conf", "{conf}/config.json"]
requires: [curl]
notice: ["{conf}/notice.sh"]
`), 0o600)
	writeGoldenInput(t, filepath.Join(dir, "example-path.yaml"), []byte(`binary:
  name: sh
  path: /bin/sh
command: ["/bin/sh", "{conf}/run.sh"]
expose: [example-path]
`), 0o600)
	writeGoldenInput(t, filepath.Join(dir, "example-hooks.yaml"), []byte(`binary:
  name: example-hooks
  path: /usr/bin/example-hooks
command: ["/usr/bin/example-hooks"]
hooks:
  start: ["{conf}/run.sh", "up"]
`), 0o600)
	writeGoldenInput(t, filepath.Join(dir, "example-capabilities.yaml"), []byte(`binary:
  name: example-capabilities
  path: /usr/bin/example-capabilities
command: ["/usr/bin/example-capabilities"]
capabilities: [CAP_NET_BIND_SERVICE]
`), 0o600)
	writeGoldenInput(t, filepath.Join(dir, "example-schedule.yaml"), []byte(`binary:
  name: sh
  path: /bin/sh
command: ["/bin/sh", "{conf}/run.sh"]
schedule: {every: 15m}
`), 0o600)
	writeGoldenInput(t, filepath.Join(dir, "example-limited.yaml"), []byte(`binary:
  name: example-limited
  release:
    github: example/limited
    version: 1.0.0
    url: example-{target}.tar.gz
    targets: {linux/amd64: linux-amd64}
command: ["{bin}/example-limited"]
`), 0o600)
	return dir
}

// goldenCase is one host bundle the golden tests build.
type goldenCase struct {
	service, platform, tool, dir string
	carried                      bool // the bundle carries a local binary
}

func (c goldenCase) name() string {
	n := c.service + "_" + strings.ReplaceAll(c.platform, "/", "-")
	if c.tool != "" {
		n += "_tool-" + c.tool
	}
	if c.dir != "" {
		n += "_dir"
	}
	if c.carried {
		n += "_carried"
	}
	return n
}

func goldenCases() []goldenCase {
	var out []goldenCase
	for _, svc := range []string{"example-client", "example-proxy", "example-tunnel", "example-web", "example-apt", "example-path", "example-hooks", "example-capabilities", "example-schedule"} {
		for _, platform := range []string{"linux/amd64", "darwin/arm64"} {
			for _, tool := range []string{"", "acme"} {
				out = append(out, goldenCase{service: svc, platform: platform, tool: tool})
			}
		}
	}
	for _, platform := range []string{"linux/amd64", "darwin/arm64"} {
		out = append(out,
			goldenCase{service: "example-client", platform: platform, dir: "/opt/example client"},
			goldenCase{service: "example-client", platform: platform, carried: true},
		)
	}
	// The other architectures of the systems above, and a system with no
	// service manager.
	for _, platform := range []string{"linux/arm64", "darwin/amd64", "plan9/386"} {
		out = append(out, goldenCase{service: "example-client", platform: platform})
	}
	return out
}

func goldenManifest(c goldenCase) string {
	m := "schema: 1\nnode: node-1\ninstance: " + c.service + "-01\nservice: " + c.service + "\nruntime: host\n"
	if c.dir != "" {
		m += "dir: " + c.dir + "\n"
	} else if strings.HasPrefix(c.platform, "linux/") {
		m += "dir: /srv/rhumb/" + c.service + "\ndir_root: /srv/rhumb\n"
	}
	return m + `ports:
  - {name: web, port: 8443, bind: [0.0.0.0], published: web.example.com}
files:
  - path: config.json
  - path: run.sh
    executable: true
`
}

// goldenSrc is the export directory of case c.
func goldenSrc(t *testing.T, c goldenCase) string {
	t.Helper()
	src := t.TempDir()
	writeGoldenInput(t, filepath.Join(src, "config.json"), []byte("{}\n"), 0o600)
	writeGoldenInput(t, filepath.Join(src, "run.sh"), []byte("echo run\n"), 0o700)
	writeGoldenInput(t, filepath.Join(src, bundle.ManifestFile), []byte(goldenManifest(c)), 0o600)
	return src
}

func goldenOptions(c goldenCase) Options {
	opt := Options{Platform: c.platform, Tool: c.tool, Download: DownloadInstall}
	if c.carried {
		opt.Binary = "/bin/sh"
	}
	return opt
}

func goldenBuild(t *testing.T, defs string, c goldenCase) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "b")
	if err := Build(defined(t, goldenSrc(t, c), defs), dst, goldenOptions(c)); err != nil {
		return "build refused: " + err.Error() + "\n"
	}
	ctl := filepath.Join(dst, "ctl")
	if out, err := exec.Command("sh", "-n", ctl).CombinedOutput(); err != nil {
		t.Errorf("%s: ctl does not parse: %s", c.name(), out)
	}
	return readString(t, ctl)
}

func checkGolden(t *testing.T, file, got string) {
	t.Helper()
	if *update {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("%v; run with -update to write it", err)
	}
	if string(want) != got {
		t.Errorf("%s differs from what the code writes now; run with -update and review the diff", file)
	}
}

// Every host bundle's ctl, or why Build refuses it, is what it was: a change
// to a golden file is a change in behaviour and must be meant.
func TestHostCtl_Golden(t *testing.T) {
	defs := goldenDefs(t)
	seen := map[string]bool{}
	for _, c := range goldenCases() {
		file := filepath.Join("testdata", "ctl", c.name()+".golden")
		seen[filepath.Base(file)] = true
		checkGolden(t, file, goldenBuild(t, defs, c))
	}
	stale, err := filepath.Glob(filepath.Join("testdata", "ctl", "*.golden"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range stale {
		if !seen[filepath.Base(f)] {
			t.Errorf("%s belongs to no case", f)
		}
	}
}

// What Describe says of every case, one line each, is what it was, and its
// error is the one Build returns.
func TestDescribe_Golden(t *testing.T) {
	defs := goldenDefs(t)
	var lines []string
	for _, c := range goldenCases() {
		src := defined(t, goldenSrc(t, c), defs)
		m, err := bundle.Read(src)
		if err != nil {
			t.Fatal(err)
		}
		opt := goldenOptions(c)
		d := Describe(m, opt)
		if err := Build(src, filepath.Join(t.TempDir(), "b"), opt); fmt.Sprint(err) != fmt.Sprint(d.Err) {
			t.Errorf("%s: Build: %v; Describe: %v", c.name(), err, d.Err)
		}
		lines = append(lines, fmt.Sprintf("%s: manager=%q platform=%q binary=%q err=%v", c.name(), d.Manager, d.Platform, d.Binary, d.Err))
	}
	slices.Sort(lines)
	checkGolden(t, filepath.Join("testdata", "describe.golden"), strings.Join(lines, "\n")+"\n")
}

func TestBuildDescribeRefuseUnsupportedRelease(t *testing.T) {
	defs := goldenDefs(t)
	c := goldenCase{service: "example-limited", platform: "darwin/arm64"}
	src := defined(t, goldenSrc(t, c), defs)
	opt := goldenOptions(c)
	m, err := bundle.Read(src)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "bundle")
	buildErr := Build(src, dst, opt)
	describeErr := Describe(m, opt).Err
	if buildErr == nil || fmt.Sprint(buildErr) != fmt.Sprint(describeErr) {
		t.Fatalf("Build: %v; Describe: %v", buildErr, describeErr)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("refusal changed the destination: %v", err)
	}
}
