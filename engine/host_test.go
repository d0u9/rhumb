package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
)

const treeHost = `env_files: [app.env]
host:
  binary: {name: app, path: "/opt/{{ (instance).values.version }}/app"}
  command: ["{bin}/app", --id, "{{ (instance).id }}", --conf, "{conf}/conf/app.json"]
  hooks: {start: ["{bin}/up"]}
`

// hostRoot is the root of treeRoot with its instance run as a host process.
func hostRoot(t *testing.T, deployment string, ships map[string]string) Renderer {
	t.Helper()
	root := treeRoot(t, treeContainer).RootPath
	files := map[string]string{
		"services/app/deploy.yaml": deployment,
		"nodes/srv.yaml":           "id: srv\nhost: host-a\ndirs: {container: /srv/docker}\ninstances:\n  - id: app-01\n    service: app\n    values: {version: v2}\n",
	}
	for name, body := range ships {
		files["services/app/bin/"+name] = body
	}
	for name, body := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	l, err := Load(root)
	if err != nil || len(l.Problems) > 0 {
		t.Fatal(err, l.Problems)
	}
	return Renderer{Data: l, RootPath: root}
}

// The manifest carries the host section with its expressions rendered, and the
// export the files it ships, byte for byte.
func TestRenderAll_HostProgram(t *testing.T) {
	const script = "#!/bin/sh\necho '{{ not a template }}'\n"
	files, err := hostRoot(t, treeHost, map[string]string{"up": script}).RenderAll([]string{"srv/app-01"})
	if err != nil {
		t.Fatal(err)
	}
	var man bundle.Manifest
	shipped := false
	for _, f := range files {
		switch filepath.ToSlash(f.Path) {
		case "srv/app/app-01/manifest.yaml":
			if man, err = bundle.Parse(f.Bytes); err != nil {
				t.Fatal(err)
			}
		case "srv/app/app-01/bin/up":
			shipped = string(f.Bytes) == script && f.Executable
		}
	}
	if man.Host == nil || man.Container != nil {
		t.Fatalf("manifest: %+v", man)
	}
	if man.Host.Binary.Path != "/opt/v2/app" || !slices.Equal(man.Host.Command, []string{"{bin}/app", "--id", "app-01", "--conf", "{conf}/conf/app.json"}) {
		t.Errorf("host: %+v", man.Host)
	}
	if !shipped || !slices.Equal(man.Host.Ships, []string{"up"}) || !slices.Equal(man.Host.EnvFiles, []string{"app.env"}) {
		t.Errorf("ships %v (%t), env files %v", man.Host.Ships, shipped, man.Host.EnvFiles)
	}
	if slices.ContainsFunc(man.Files, func(f bundle.File) bool { return strings.HasPrefix(f.Path, "bin/") }) {
		t.Errorf("a shipped file is listed as an output: %v", man.Files)
	}
}

// Each section serves its own runtime, and neither is needed for the other.
func TestRenderAll_SectionOfAnotherRuntimeIsLeftOut(t *testing.T) {
	files, err := hostRoot(t, treeContainer, nil).RenderAll([]string{"srv/app-01"})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if filepath.Base(f.Path) == bundle.ManifestFile && (strings.Contains(string(f.Bytes), "host:") || strings.Contains(string(f.Bytes), "container:")) {
			t.Errorf("manifest:\n%s", f.Bytes)
		}
	}
}

func TestRenderAll_HostRefusals(t *testing.T) {
	const plain = "host: {binary: {name: app, path: /app}, command: [/app]}\n"
	for _, tc := range []struct{ name, deployment, want string }{
		{"an expression that becomes no path", "host: {binary: {name: app, path: /app}, command: [/app], notice: ['{{ (instance).id }}']}\n", `host: notice: program "app-01" is not a path`},
		{"an expression that fails", "host: {binary: {name: app, path: /app}, command: ['{{ required nil `example` }}']}\n", "example"},
		{"an env file in another format", "env_files: [conf/app.json]\n" + plain, "env_files: conf/app.json: line 1: is not NAME=VALUE"},
		{"an env file nothing renders", "env_files: [other.env]\n" + plain, "env_files: the service renders no file other.env"},
	} {
		_, err := hostRoot(t, tc.deployment, nil).RenderAll([]string{"srv/app-01"})
		if err == nil || !strings.Contains(err.Error(), "srv/app-01: ") || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", tc.name, err, tc.want)
		}
	}
	r := hostRoot(t, plain, map[string]string{"up": "up"})
	bin := filepath.Join(r.RootPath, "services/app/bin")
	if err := os.Mkdir(filepath.Join(bin, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if ships, err := r.ships("app"); err != nil || !slices.Equal(ships, []string{"up"}) {
		t.Errorf("a subdirectory is left out: %v, %v", ships, err)
	}
	if err := os.Symlink("up", filepath.Join(bin, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RenderAll([]string{"srv/app-01"}); err == nil || !strings.Contains(err.Error(), "bin/link: only regular files are shipped") {
		t.Errorf("a link: %v", err)
	}
}

// A link in place of the directory would ship files from outside the service.
func TestHostShipsNothingThroughALink(t *testing.T) {
	r := hostRoot(t, "host: {binary: {name: app, path: /app}, command: [/app]}\n", nil)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "example"), []byte("example"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(r.RootPath, "services/app/bin")); err != nil {
		t.Fatal(err)
	}
	if files, err := r.RenderAll([]string{"srv/app-01"}); err == nil || !strings.Contains(err.Error(), "services/app/bin: ") {
		t.Errorf("exported %d files, %v", len(files), err)
	}
}

// rhumb check reports what a host program cannot ship.
func TestLoad_ReportsWhatCannotBeShipped(t *testing.T) {
	r := hostRoot(t, "host: {binary: {name: app, release: {version: '1', url: app}}, command: ['{bin}/app']}\n", nil)
	bin := filepath.Join(r.RootPath, "services/app/bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "app"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := Load(r.RootPath)
	if err != nil || len(l.Problems) != 1 || l.Problems[0].File != "services/app/bin" || !strings.Contains(l.Problems[0].Message, "bin/app has the name of a program") {
		t.Errorf("got %v, %v", l.Problems, err)
	}
}

// An env file that an each pattern renders for another instance is not named
// to this one's service manager, which would refuse to start without it.
func TestHostEnvFilesAreThoseRenderedHere(t *testing.T) {
	root := hostRoot(t, treeHost, nil).RootPath
	for name, body := range map[string]string{
		"services/app/confgen.yaml": "auth: none\ndefaults: document\nfiles: [{tree: bundle}, {template: x.tmpl, each: sites, output: 'sites/{key}.env'}]\n",
		"services/app/x.tmpl":       "A=1\n",
		"services/app/deploy.yaml":  "env_files: [sites/a.env, sites/b.env]\nhost: {binary: {name: app, path: /app}, command: [/app]}\n",
		"nodes/srv.yaml": "id: srv\nhost: host-a\ndirs: {container: /srv/docker}\ninstances:\n  - {id: app-01, service: app, values: {sites: {a: {}}}}\n" +
			"  - {id: app-02, service: app, values: {sites: {b: {}}}}\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	l, err := Load(root)
	if err != nil || len(l.Problems) > 0 {
		t.Fatal(err, l.Problems)
	}
	man := onlyManifest(t, Renderer{Data: l, RootPath: root}, "srv/app-02")
	if !slices.Equal(man.Host.EnvFiles, []string{"sites/b.env"}) {
		t.Errorf("env files %v", man.Host.EnvFiles)
	}
}

// The mode of an env file does not depend on who writes the compose file.
func TestOwnComposeKeepsEnvFilesPrivate(t *testing.T) {
	const deployment = "env_files: [app.env]\nhost: {binary: {name: app, path: /app}, command: [/app]}\ncontainer: {compose: tools/run.sh}\n"
	man := onlyManifest(t, treeRoot(t, deployment), "srv/app-01")
	i := slices.IndexFunc(man.Files, func(f bundle.File) bool { return f.Path == "app.env" })
	if i < 0 || man.Files[i].Mode != "0600" {
		t.Errorf("files %+v", man.Files)
	}
}

func onlyManifest(t *testing.T, r Renderer, instance string) bundle.Manifest {
	t.Helper()
	files, err := r.RenderAll([]string{instance})
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(files, func(f File) bool { return filepath.Base(f.Path) == bundle.ManifestFile })
	if i < 0 {
		t.Fatal("no manifest")
	}
	man, err := bundle.Parse(files[i].Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return man
}

// An expression that will not parse is a problem of the root, before anything
// is exported.
func TestLoad_ReportsAHostExpressionThatWillNotParse(t *testing.T) {
	root := treeRoot(t, treeContainer).RootPath
	if err := os.WriteFile(filepath.Join(root, "services/app/deploy.yaml"), []byte("host: {binary: {name: app, path: /app}, command: [/app, '{{ nothing }}']}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Problems) != 1 || l.Problems[0].File != "services/app/deploy.yaml" || !strings.Contains(l.Problems[0].Message, `host: template: expression:1: function "nothing" not defined`) {
		t.Errorf("got %v", l.Problems)
	}
}

// What a host section gives ends up in a command line, so no expression in it
// reaches a credential, for an instance or a device profile.
func TestHostSectionReachesNoCredential(t *testing.T) {
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../examples/conf")); err != nil {
		t.Fatal(err)
	}
	for expression, want := range map[string]string{
		"{{ secret `example` }}": "no own secret",
		// A hop would carry the credential to present there.
		"{{ (instance).id }}/{{ (node).id }}/{{ len upstreams }}": "",
	} {
		text := "host: {binary: {name: app, path: /app}, command: [/app, \"" + expression + "\"]}\n"
		if err := os.WriteFile(filepath.Join(root, "services/sslocal/deploy.yaml"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		l, err := Load(root)
		if err != nil || len(l.Problems) > 0 {
			t.Fatal(err, l.Problems)
		}
		r := Renderer{Data: l, RootPath: root}
		for _, id := range []string{"laptop-browser", "hel1/sslocal-hel01"} {
			ref, err := r.findTarget(id)
			if err != nil {
				t.Fatal(err)
			}
			man, err := r.manifestFor(id, ref, []artefact{{Output: "config.json"}})
			if want != "" {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("%s: %s: got %v, want %q", id, expression, err, want)
				}
			} else if err != nil || man.Host.Command[1] != man.Instance+"/"+man.Node+"/0" {
				t.Errorf("%s: %v, %v", id, man, err)
			}
		}
	}
}
