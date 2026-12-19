package deploy

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/internal/testfixture"
)

func TestBundleEachPrunesRemovedOutputsAndRestarts(t *testing.T) {
	t.Run("read only", func(t *testing.T) { testBundleEachRemoval(t, false) })
	t.Run("writable", func(t *testing.T) { testBundleEachRemoval(t, true) })
}

func testBundleEachRemoval(t *testing.T, writable bool) {
	t.Helper()
	base := t.TempDir()
	dir, dst := filepath.Join(base, "install"), filepath.Join(base, "bundle")
	root := eachServiceRoot(t, dir, writable)
	env := []string{"COMPOSE=" + fakeCompose(t, base), "PATH=" + fakeDocker(t) + ":" + os.Getenv("PATH"),
		"SUDO_UID=" + strconv.Itoa(os.Getuid()), "SUDO_GID=" + strconv.Itoa(os.Getgid())}

	buildEachBundle(t, root, dst, "{sites: {beta: edge, alpha: apps}}")
	if out, err := ctlRun(t, dst, env, "install"); err != nil {
		t.Fatalf("first install: %v\n%s", err, out)
	}
	for _, tc := range []struct{ values, removed string }{
		{"{alpha: apps}", "sites/beta.conf"},
		{"{}", "sites/alpha.conf"},
	} {
		buildEachBundle(t, root, dst, "{sites: "+tc.values+"}")
		check := readString(t, filepath.Join(dst, "compose.check.yaml"))
		if !strings.Contains(check, filepath.Join(dir, ".rhumb-next/mnt/sites")) {
			t.Errorf("check does not read the staged directory for %s", tc.values)
		}
		man, err := bundle.Read(dst)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range man.Files {
			if f.Path == tc.removed {
				t.Errorf("bundle manifest still lists %s", tc.removed)
			}
		}
		if exists(filepath.Join(dst, "files", tc.removed)) {
			t.Errorf("bundle still contains %s", tc.removed)
		}
		calls := filepath.Join(base, "calls")
		if err := os.Remove(calls); err != nil {
			t.Fatal(err)
		}
		out, err := ctlRun(t, dst, env, "install")
		if err != nil {
			t.Fatalf("install after removing %s: %v\n%s", tc.removed, err, out)
		}
		if fi, err := os.Stat(filepath.Join(dir, "mnt/sites")); err != nil || !fi.IsDir() {
			t.Fatalf("install lost the mount directory: %v", err)
		}
		if exists(filepath.Join(dir, "mnt", tc.removed)) || !strings.Contains(out, "removed mnt/"+tc.removed) {
			t.Errorf("install did not prune %s:\n%s", tc.removed, out)
		}
		if placed := readString(t, filepath.Join(dir, ".rhumb-placed")); strings.Contains(placed, tc.removed) {
			t.Errorf("placed list still includes %s", tc.removed)
		}
		if got := readString(t, calls); !strings.Contains(got, "restart app-01") {
			t.Errorf("removing %s did not restart the container:\n%s", tc.removed, got)
		}
	}
}

func TestBundleEachReplacesOldPathShapes(t *testing.T) {
	for _, tc := range []struct{ name, before, after, oldFile, newFile string }{
		{"case rename", "{flat: {alpha: old}}", "{flat: {Alpha: new}}", "alpha", "Alpha"},
		{"file to directory", "{flat: {alpha: old}}", "{nested: {alpha: new}}", "alpha", "alpha/site.conf"},
		{"directory to file", "{nested: {alpha: old}}", "{flat: {alpha: new}}", "alpha/site.conf", "alpha"},
		{"case rename with file to directory", "{flat: {alpha: old}}", "{nested: {Alpha: new}}", "alpha", "Alpha/site.conf"},
		{"case rename with directory to file", "{nested: {alpha: old}}", "{flat: {Alpha: new}}", "alpha/site.conf", "Alpha"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, dir, dst, env := eachShapeFixture(t)
			buildEachBundle(t, root, dst, tc.before)
			if out, err := ctlRun(t, dst, env, "install"); err != nil {
				t.Fatalf("first install: %v\n%s", err, out)
			}
			buildEachBundle(t, root, dst, tc.after)
			if out, err := ctlRun(t, dst, env, "install"); err != nil {
				t.Fatalf("transition: %v\n%s", err, out)
			}
			if got := readString(t, filepath.Join(dir, tc.newFile)); got != "new\n" {
				t.Errorf("new file = %q", got)
			}
			if got := readString(t, filepath.Join(dir, ".rhumb-backup", tc.oldFile)); got != "old\n" {
				t.Errorf("backup = %q", got)
			}
		})
	}
}

func TestBundleEachReusesPathsAcrossRepeatedShapeChanges(t *testing.T) {
	root, dir, dst, env := eachShapeFixture(t)
	for _, values := range []string{"{flat: {alpha: first}}", "{nested: {alpha: second}}", "{flat: {alpha: third}}"} {
		buildEachBundle(t, root, dst, values)
		if out, err := ctlRun(t, dst, env, "install"); err != nil {
			t.Fatalf("install %s: %v\n%s", values, err, out)
		}
	}
	if got := readString(t, filepath.Join(dir, "alpha")); got != "third\n" {
		t.Errorf("current file = %q", got)
	}
	if got := readString(t, filepath.Join(dir, ".rhumb-backup/alpha/site.conf")); got != "second\n" {
		t.Errorf("recent backup = %q", got)
	}
	if got := readString(t, filepath.Join(dir, ".rhumb-backup/.previous/alpha")); got != "first\n" {
		t.Errorf("previous backup = %q", got)
	}
}

func TestBundleEachRefusesUntrackedShapeConflictBeforeWriting(t *testing.T) {
	root, dir, dst, env := eachShapeFixture(t)
	buildEachBundle(t, root, dst, "{flat: {beta: old}, nested: {alpha: old}}")
	if out, err := ctlRun(t, dst, env, "install"); err != nil {
		t.Fatalf("first install: %v\n%s", err, out)
	}
	testfixture.WriteFile(t, filepath.Join(dir, "alpha/untracked"), "keep")
	buildEachBundle(t, root, dst, "{flat: {alpha: new, beta: new}}")
	if out, err := ctlRun(t, dst, env, "install"); err == nil || !strings.Contains(out, "alpha/untracked") {
		t.Fatalf("install = %v, %s", err, out)
	}
	for file, want := range map[string]string{"alpha/untracked": "keep", "alpha/site.conf": "old\n", "beta": "old\n"} {
		if got := readString(t, filepath.Join(dir, file)); got != want {
			t.Errorf("%s = %q, want %q", file, got, want)
		}
	}
}

func TestBundleEachDoesNotTreatAnUntrackedHardLinkAsAPlacement(t *testing.T) {
	root, dir, dst, env := eachShapeFixture(t)
	buildEachBundle(t, root, dst, "{flat: {alpha: old}}")
	if out, err := ctlRun(t, dst, env, "install"); err != nil {
		t.Fatalf("first install: %v\n%s", err, out)
	}
	untracked := filepath.Join(dir, "beta")
	if err := os.Link(filepath.Join(dir, "alpha"), untracked); err != nil {
		t.Fatal(err)
	}
	buildEachBundle(t, root, dst, "{nested: {beta: new}}")
	if out, err := ctlRun(t, dst, env, "install"); err == nil || !strings.Contains(out, "untracked path") {
		t.Fatalf("install = %v, %s", err, out)
	}
	if got := readString(t, untracked); got != "old\n" {
		t.Errorf("untracked file = %q", got)
	}
	if got := readString(t, filepath.Join(dir, "alpha")); got != "old\n" {
		t.Errorf("old placement = %q", got)
	}
}

func eachShapeFixture(t *testing.T) (root, dir, dst string, env []string) {
	t.Helper()
	base := t.TempDir()
	dir, dst = filepath.Join(base, "install"), filepath.Join(base, "bundle")
	root = eachServiceRoot(t, dir, false)
	testfixture.WriteFile(t, filepath.Join(root, "services/app/confgen.yaml"), `auth: none
defaults: document
files:
  - {template: site.tmpl, each: flat, output: '{key}'}
  - {template: site.tmpl, each: nested, output: '{key}/site.conf'}
`)
	testfixture.WriteFile(t, filepath.Join(root, "services/app/docker.yaml"), fmt.Sprintf("defaults: {image: example:1, pull: never, dir: %q}\n", dir))
	env = []string{"COMPOSE=" + fakeCompose(t, base), "PATH=" + fakeDocker(t) + ":" + os.Getenv("PATH"),
		"SUDO_UID=" + strconv.Itoa(os.Getuid()), "SUDO_GID=" + strconv.Itoa(os.Getgid())}
	return root, dir, dst, env
}

func eachServiceRoot(t *testing.T, dir string, writable bool) string {
	t.Helper()
	root := t.TempDir()
	for name, body := range map[string]string{
		"services/app/confgen.yaml": `auth: none
defaults: document
files:
  - {template: app.tmpl, output: app.conf}
  - {template: site.tmpl, each: sites, output: 'sites/{key}.conf'}
`,
		"services/app/app.tmpl":  "main\n",
		"services/app/site.tmpl": "{{ (item).value }}\n",
		"services/app/docker.yaml": fmt.Sprintf(`defaults: {image: example:1, pull: never, dir: %q}
mounts: {sites: {target: /etc/app/sites, writable: %t}}
restart_on: [sites/]
check: [example, check]
`, dir, writable),
		"networks.yaml": "networks: [{name: internet}]\nuniversal: internet\n",
		"hosts.yaml":    "hosts: {host-a: {endpoints: {internet: {address: 203.0.113.10}}}}\n",
	} {
		testfixture.WriteFile(t, filepath.Join(root, name), body)
	}
	return root
}

func buildEachBundle(t *testing.T, root, dst, values string) {
	t.Helper()
	testfixture.WriteFile(t, filepath.Join(root, "nodes/srv.yaml"), `id: srv
host: host-a
runtime: docker
instances:
  - id: app-01
    service: app
    values: `+values+`
`)
	loaded, err := engine.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	r := engine.Renderer{Data: loaded, RootPath: root}
	files, err := r.RenderAll([]string{"srv/app-01"})
	if err != nil {
		t.Fatal(err)
	}
	export := t.TempDir()
	for _, f := range files {
		testfixture.WriteFile(t, filepath.Join(export, f.Path), string(f.Bytes))
	}
	if err := Build(filepath.Join(export, "srv/app/app-01"), dst, Options{}); err != nil {
		t.Fatal(err)
	}
}

func TestBundleEachPreservesPlacementRulesForAbsentKey(t *testing.T) {
	base := t.TempDir()
	dir, dst := filepath.Join(base, "install"), filepath.Join(base, "bundle")
	root := eachServiceRoot(t, dir, false)
	testfixture.WriteFile(t, filepath.Join(root, "services/app/confgen.yaml"), `auth: none
defaults: document
files:
  - {template: app.tmpl, output: app.conf}
  - {template: site.tmpl, each: sites, output: 'sites/{key}/site.conf'}
`)
	testfixture.WriteFile(t, filepath.Join(root, "services/app/docker.yaml"), fmt.Sprintf(`defaults: {image: example:1, pull: never, dir: %q}
mounts: {sites/alpha: {target: /etc/app/sites/alpha}}
files: {sites/alpha/site.conf: {mode: '0600'}}
restart_on: [sites/alpha/, sites/alpha/site.conf]
`, dir))
	buildEachBundle(t, root, dst, "{sites: {alpha: apps}}")
	man, err := bundle.Read(dst)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range man.Files {
		if f.Path == "sites/alpha/site.conf" && f.Mode != "0600" {
			t.Errorf("mode = %q, want 0600", f.Mode)
		}
	}
	buildEachBundle(t, root, dst, "{}")
	man, err = bundle.Read(dst)
	if err != nil {
		t.Fatal(err)
	}
	if len(man.Files) != 1 || man.Files[0].Path != "app.conf" {
		t.Errorf("files = %v", man.Files)
	}
	c := man.Container
	if len(c.Mounts) != 1 || !c.Mounts[0].AllowEmpty || len(c.RestartOn) != 2 {
		t.Errorf("after removing alpha, mounts = %v, restart_on = %v", c.Mounts, c.RestartOn)
	}
}
