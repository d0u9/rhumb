package confgen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func treeRoot(t *testing.T, manifest string, files map[string]string) *Root {
	t.Helper()
	root := t.TempDir()
	svc := filepath.Join(root, ServicesDir, "app")
	writeFile(t, filepath.Join(svc, ManifestFilename), manifest)
	for name, body := range files {
		writeFile(t, filepath.Join(svc, filepath.FromSlash(name)), body)
	}
	r, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// A tree is every file below it: a template rendered without its suffix,
// any other file copied, its execute bit kept, the order the paths'. What
// exclude names is left out, and a pattern matching nothing is no error.
func TestLoad_ExpandsATree(t *testing.T) {
	r := treeRoot(t, `
auth: none
defaults: document
files:
  - {template: top.tmpl, output: app.env}
  - tree: bundle
    output: opt
    exclude: ["*.md", __pycache__, nothing-here, "docs/"]
`, map[string]string{
		"top.tmpl":                     "x",
		"bundle/conf/app.conf.tmpl":    "{{ 1 }}",
		"bundle/conf/logo.png":         "\x89PNG\x00",
		"bundle/run.sh":                "#!/bin/sh\n",
		"bundle/README.md":             "doc",
		"bundle/lib/__pycache__/x.pyc": "x",
		"bundle/lib/mod.py":            "pass\n",
		"bundle/docs/a.txt":            "doc",
	})
	s := r.Services[0]
	if s.Invalid {
		t.Fatal(problemMessage(r, s.Dir, ManifestFilename))
	}
	var got []string
	for _, f := range s.Manifest.Renders() {
		kind := "render " + f.Template
		if f.Copy != "" {
			kind = "copy " + f.Copy
		}
		got = append(got, f.Output+" <- "+kind)
	}
	want := []string{
		"app.env <- render top.tmpl",
		"opt/conf/app.conf <- render bundle/conf/app.conf.tmpl",
		"opt/conf/logo.png <- copy bundle/conf/logo.png",
		"opt/lib/mod.py <- copy bundle/lib/mod.py",
		"opt/run.sh <- copy bundle/run.sh",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestLoad_CopiedFileKeepsItsExecuteBit(t *testing.T) {
	root := t.TempDir()
	svc := filepath.Join(root, ServicesDir, "app")
	writeFile(t, filepath.Join(svc, ManifestFilename), "auth: none\ndefaults: document\nfiles: [{tree: b}]\n")
	writeFile(t, filepath.Join(svc, "b", "tool"), "#!/bin/sh\n")
	writeFile(t, filepath.Join(svc, "b", "data"), "x")
	if err := os.Chmod(filepath.Join(svc, "b", "tool"), 0o755); err != nil {
		t.Fatal(err)
	}
	r, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range r.Services[0].Manifest.Renders() {
		if f.Executable() != (f.Output == "tool") {
			t.Errorf("%s: executable %t", f.Output, f.Executable())
		}
	}
}

func TestLoad_RefusesOutputsThatCollideOrEscape(t *testing.T) {
	for _, tc := range []struct {
		name, manifest string
		files          map[string]string
		want           string
	}{
		{"an absolute output", "files: [{template: t, output: /etc/x}]", nil, "absolute"},
		{"an output leaving the directory", "files: [{template: t, output: ../x}]", nil, "leaves the instance's directory"},
		{"the directory itself", "files: [{template: t, output: .}]", nil, "the instance's directory itself"},
		{"an unclean output", "files: [{template: t, output: a//b}]", nil, "not clean"},
		{"a nested manifest", "files: [{template: t, output: conf/manifest.yaml}]", nil, "name of the instance's manifest"},
		{"a control character", "files: [{template: t, output: \"a\\tb\"}]", nil, "control character"},
		{"a file where a directory is needed", "files: [{template: t, output: conf}, {template: t, output: conf/a}]", nil, "needs it to be a directory"},
		{"two outputs differing in case", "files: [{template: t, output: A.conf}, {template: t, output: a.conf}]", nil, "differ only in case"},
		{"a tree colliding with a template", "files: [{template: t, output: a}, {tree: b}]", map[string]string{"b/a": "x"}, "written twice"},
		{"an empty tree", "files: [{tree: b, exclude: [x]}]", map[string]string{"b/x": "x"}, "holds no file"},
		{"a tree that is missing", "files: [{tree: b}]", nil, "tree b"},
		{"a tree outside the service", "files: [{tree: ../b}]", nil, "inside the service"},
		{"a tree with a template", "files: [{tree: b, template: t}]", nil, "exclude each other"},
		{"exclude without a tree", "files: [{template: t, output: a, exclude: [x]}]", nil, "exclude without tree"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := treeRoot(t, "auth: none\ndefaults: document\n"+tc.manifest+"\n", tc.files)
			if got := problemMessage(r, r.Services[0].Dir, ManifestFilename); !strings.Contains(got, tc.want) {
				t.Fatalf("Broken = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestLoad_RefusesASymlinkInATree(t *testing.T) {
	root := t.TempDir()
	svc := filepath.Join(root, ServicesDir, "app")
	writeFile(t, filepath.Join(svc, ManifestFilename), "auth: none\ndefaults: document\nfiles: [{tree: b}]\n")
	writeFile(t, filepath.Join(svc, "b", "real"), "x")
	if err := os.Symlink("real", filepath.Join(svc, "b", "link")); err != nil {
		t.Fatal(err)
	}
	r, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := problemMessage(r, r.Services[0].Dir, ManifestFilename); !strings.Contains(got, "not a regular file") {
		t.Fatalf("Broken = %q", got)
	}
}

func TestLoad_RefusesATreeThatIsASymlink(t *testing.T) {
	root := t.TempDir()
	svc := filepath.Join(root, ServicesDir, "app")
	writeFile(t, filepath.Join(svc, ManifestFilename), "auth: none\ndefaults: document\nfiles: [{tree: b}]\n")
	writeFile(t, filepath.Join(svc, "real", "x"), "x")
	if err := os.Symlink("real", filepath.Join(svc, "b")); err != nil {
		t.Fatal(err)
	}
	r, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := problemMessage(r, r.Services[0].Dir, ManifestFilename); !strings.Contains(got, "symbolic link") {
		t.Fatalf("Broken = %q", got)
	}
}

func TestLoad_DeployDirectoryTakesNoTree(t *testing.T) {
	root := t.TempDir()
	svc := filepath.Join(root, ServicesDir, "app")
	writeFile(t, filepath.Join(svc, ManifestFilename), "auth: none\ndefaults: document\ntemplate: t\noutput: a\n")
	writeFile(t, filepath.Join(svc, DeployDir, ManifestFilename), "defaults: document\nfiles: [{tree: b}]\n")
	r, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := problemMessage(r, r.Services[0].Dir, DeployDir, ManifestFilename); !strings.Contains(got, "only for a service's own files") {
		t.Fatalf("deployment manifest problem = %q", got)
	}
}

func TestMatchExclude(t *testing.T) {
	for _, tc := range []struct {
		pattern, rel string
		dir, want    bool
	}{
		{"*.md", "README.md", false, true},
		{"*.md", "a/b/c.md", false, true},
		{"__pycache__", "lib/__pycache__", true, true},
		{"conf/*.yaml", "conf/a.yaml", false, true},
		{"conf/*.yaml", "x/conf/a.yaml", false, false},
		{"docs/", "docs", true, true},
		{"docs/", "docs", false, false},
		{"*.md", "a.mdx", false, false},
	} {
		if got := MatchExclude(tc.pattern, tc.rel, tc.dir); got != tc.want {
			t.Errorf("MatchExclude(%q, %q, %t) = %t", tc.pattern, tc.rel, tc.dir, got)
		}
	}
}
