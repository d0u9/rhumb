package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/d0u9/rhumb/bundle"
)

// treeRoot is one containerised instance of a service whose files are a
// tree, and whose deploy.yaml is deployment.
func treeRoot(t *testing.T, deployment string) Renderer {
	t.Helper()
	root := t.TempDir()
	write := func(path, body string, mode os.FileMode) {
		t.Helper()
		p := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("services/app/confgen.yaml", "auth: none\ndefaults: document\nfiles: [{tree: bundle}]\n", 0o644)
	write("services/app/defaults.yaml", "{}\n", 0o644)
	write("services/app/bundle/conf/app.json.tmpl", `{"id":"{{ (instance).id }}"}`, 0o644)
	write("services/app/bundle/conf/raw.json", `{"a":1}`, 0o644)
	write("services/app/bundle/conf/logo.png", "\x89PNG\r\n\x00\xff", 0o644)
	write("services/app/bundle/tools/run.sh", "echo run\n", 0o644)
	write("services/app/bundle/tools/helper", "#!/bin/sh\n", 0o755)
	write("services/app/bundle/input.json.tmpl", "{}", 0o644)
	write("services/app/bundle/app.env.tmpl", "ID={{ (instance).id }}\n", 0o644)
	write("services/app/bundle/conf/more.env", "MORE='a $b'\n", 0o644)
	write("services/app/deploy.yaml", deployment, 0o644)
	write("nodes/srv.yaml", "id: srv\nhost: host-a\ndirs: {container: /srv/docker}\nruntime: docker\ninstances:\n  - id: app-01\n    service: app\n", 0o644)
	write("networks.yaml", "networks: [{name: internet}]\nuniversal: internet\n", 0o644)
	write("hosts.yaml", "hosts: {host-a: {endpoints: {internet: {address: 203.0.113.10}}}}\n", 0o644)
	l, err := Load(root)
	if err != nil || len(l.Problems) > 0 {
		t.Fatal(err, l.Problems)
	}
	return Renderer{Data: l, RootPath: root}
}

const treeContainer = `
container:
  mounts:
    conf: {target: /etc/app}
    tools: {target: /opt/tools, mode: "0600", owner: "1000:1000"}
  files:
    input.json: {mode: "0600"}
  defaults: {image: example:1}
`

// A tree's files reach the export at their paths: a template rendered, a
// copied file byte for byte with no JSON layout applied. A mount holds the
// outputs below its directory, each placed at its own path there, and an
// executable file gets an execute bit wherever its mode reads.
func TestRenderAll_TreeAndMountsByDirectory(t *testing.T) {
	m := treeRoot(t, treeContainer)
	files, err := m.RenderAll([]string{"srv/app-01"})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]File{}
	for _, f := range files {
		got[filepath.ToSlash(f.Path)] = f
	}
	base := "srv/app/app-01/"
	if b := string(got[base+"conf/raw.json"].Bytes); b != `{"a":1}` {
		t.Errorf("copied JSON was changed: %q", b)
	}
	if b := string(got[base+"conf/logo.png"].Bytes); b != "\x89PNG\r\n\x00\xff" {
		t.Errorf("binary file was changed: %q", b)
	}
	if b := string(got[base+"conf/app.json"].Bytes); !strings.Contains(b, "\n  \"id\": \"app-01\"") {
		t.Errorf("rendered JSON = %q", b)
	}
	if !got[base+"tools/helper"].Executable || got[base+"tools/helper"].Mode() != 0o700 {
		t.Errorf("helper is not executable: %+v", got[base+"tools/helper"])
	}

	var man struct {
		Files []struct {
			Path, Place, Mode string
		} `yaml:"files"`
		Container struct {
			Mounts []struct {
				Source, Target string
				RO             bool `yaml:"ro"`
				Owner          string
			} `yaml:"mounts"`
		} `yaml:"container"`
	}
	if err := yaml.Unmarshal(got[base+"manifest.yaml"].Bytes, &man); err != nil {
		t.Fatal(err)
	}
	placed := map[string]string{}
	for _, f := range man.Files {
		placed[f.Path] = f.Place + " " + f.Mode
	}
	for path, want := range map[string]string{
		"conf/app.json": "mnt/conf/app.json 0644",
		"conf/logo.png": "mnt/conf/logo.png 0644",
		"tools/run.sh":  "mnt/tools/run.sh 0700",
		"tools/helper":  "mnt/tools/helper 0700",
		"input.json":    "input.json 0600",
	} {
		if placed[path] != want {
			t.Errorf("%s placed %q, want %q", path, placed[path], want)
		}
	}
	mounts := map[string]string{}
	for _, mt := range man.Container.Mounts {
		mounts[mt.Target] = mt.Source
		if (mt.Owner == "1000:1000") != (mt.Target == "/opt/tools") {
			t.Errorf("mount %s owner %q", mt.Target, mt.Owner)
		}
	}
	if mounts["/etc/app"] != "/srv/docker/app/mnt/conf" || mounts["/opt/tools"] != "/srv/docker/app/mnt/tools" {
		t.Errorf("mounts = %v", mounts)
	}
}

func TestRenderAll_RefusesWhatPlacementCannotDo(t *testing.T) {
	empty := strings.Replace(treeContainer, "tools: {", "empty: {", 1)
	for _, tc := range []struct{ name, deployment, want string }{
		{"a mount holding nothing", empty, "renders no file below"},
		{"restart_on naming no output", treeContainer + "  restart_on: [conf/nothing.json, gone/]\n", "restart_on \"conf/nothing.json\" names no output"},
		{"an env file nothing renders", "env_files: [missing.env]\n" + treeContainer, "env_files: the service renders no file missing.env"},
		{"an output inside state", "container: {state: {conf: /etc/app}, defaults: {image: example:1}}\n", "inside state.conf"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := treeRoot(t, tc.deployment).RenderAll([]string{"srv/app-01"})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestRenderAll_CarriesContainerCommand(t *testing.T) {
	for _, tc := range []struct {
		yaml string
		want []string
	}{
		{"[run, 'two words', '']", []string{"run", "two words", ""}},
		{"[]", []string{}},
	} {
		c := renderedContainer(t, "  command: "+tc.yaml+"\n")
		if c.Command == nil || !slices.Equal([]string(*c.Command), tc.want) {
			t.Fatalf("command %s did not round-trip: %v", tc.yaml, c.Command)
		}
	}
}

func TestRenderAll_CarriesContainerEntrypoint(t *testing.T) {
	c := renderedContainer(t, "  entrypoint: [/bin/sh, -c, 'exec app $1', '']\n")
	if want := []string{"/bin/sh", "-c", "exec app $1", ""}; !slices.Equal([]string(c.Entrypoint), want) || c.Command != nil {
		t.Fatalf("entrypoint = %q, command = %v", c.Entrypoint, c.Command)
	}
}

// renderedContainer is the container of the manifest rendered with more in its section.
func renderedContainer(t *testing.T, more string) *bundle.Container {
	t.Helper()
	files, err := treeRoot(t, treeContainer+more).RenderAll([]string{"srv/app-01"})
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(files, func(f File) bool { return filepath.Base(f.Path) == bundle.ManifestFile })
	if i < 0 {
		t.Fatal("missing manifest")
	}
	m, err := bundle.Parse(files[i].Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return m.Container
}

func TestRenderAll_RefusesAnOutputUnderTheRuntimeDirectory(t *testing.T) {
	root := treeRoot(t, "container: {defaults: {image: example:1}}\n").RootPath
	p := filepath.Join(root, "services/app/bundle", bundle.RuntimeDir, "x.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	l, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Renderer{Data: l, RootPath: root}.RenderAll([]string{"srv/app-01"})
	if err == nil || !strings.Contains(err.Error(), "is where install puts what the container sees") {
		t.Fatalf("err = %v", err)
	}
}

func TestContainerEnvironmentFileMovesWithRuntime(t *testing.T) {
	// In the order they are written, which is the order they are read.
	r := treeRoot(t, "env_files: [app.env, conf/more.env]\ncontainer: {defaults: {image: example:1}}\n")
	files, err := r.RenderAll([]string{"srv/app-01"})
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if filepath.Base(file.Path) != bundle.ManifestFile {
			continue
		}
		m, err := bundle.Parse(file.Bytes)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(m.Container.EnvFiles, []string{"mnt/app.env", "mnt/conf/more.env"}) {
			t.Fatalf("env_files: %v", m.Container.EnvFiles)
		}
		for _, f := range m.Files {
			if f.Path == "app.env" && f.Place == "mnt/app.env" && f.Mode == "0600" {
				return
			}
		}
	}
	t.Fatal("missing runtime environment file")
}

func TestDeclaredRuntimeOutputs(t *testing.T) {
	for _, tc := range []string{
		"container:\n  runtime: [conf]\n  files: {conf/raw.json: {mode: \"0600\"}}\n  defaults: {image: example:1}\n",
		"container:\n  runtime: [conf]\n  compose: input.json\n  files: {conf/raw.json: {mode: \"0600\"}}\n",
	} {
		r := treeRoot(t, tc)
		files, err := r.RenderAll([]string{"srv/app-01"})
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if filepath.Base(file.Path) != bundle.ManifestFile {
				continue
			}
			m, err := bundle.Parse(file.Bytes)
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range m.Files {
				switch f.Path {
				case "conf/raw.json":
					if f.Place != "mnt/conf/raw.json" || f.Mode != "0600" {
						t.Fatal(f)
					}
				case "tools/run.sh":
					if f.Place != "tools/run.sh" {
						t.Fatal(f)
					}
				}
			}
		}
	}
}

func TestRuntimeDirectoryMustHoldAnOutput(t *testing.T) {
	for root, want := range map[string]string{"cnof": "renders no file below cnof/", "MNT/conf": "without mnt/"} {
		for _, service := range []string{"defaults: {image: example:1}\n", "compose: input.json\n"} {
			r := treeRoot(t, "container:\n  runtime: ["+root+"]\n  "+service)
			if _, err := r.RenderAll([]string{"srv/app-01"}); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s: %v", root, err)
			}
		}
	}
}

func TestRenderAll_CarriesContainerAssets(t *testing.T) {
	r := treeRoot(t, strings.Replace(treeContainer, "mounts:\n", "mounts:\n    resources: {target: /app/resources, mode: \"0600\"}\n", 1)+`
assets:
  - github: example-org/project
    version: latest
    name: resources.tar.gz
    destination: resources
    overlay: {settings.json: input.json}
`)
	files, err := r.RenderAll([]string{"srv/app-01"})
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(files, func(f File) bool { return filepath.Base(f.Path) == bundle.ManifestFile })
	if i < 0 {
		t.Fatal("missing manifest")
	}
	m, err := bundle.Parse(files[i].Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Container.Assets) != 1 || m.Container.Assets[0].Name != "resources.tar.gz" {
		t.Fatal("asset declaration missing")
	}
	mount, ok := m.Container.AssetMount("resources")
	if !ok || !mount.ReadOnly || mount.FileMode != "0600" {
		t.Fatalf("asset mount: %+v", mount)
	}
}
