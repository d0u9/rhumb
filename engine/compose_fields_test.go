package engine

import (
	"encoding/json"
	"flag"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/internal/golden"
	"github.com/d0u9/rhumb/inventory"
)

var updateComposeFields = flag.Bool("update-compose-fields", false, "write compose field baselines")

func TestComposeFieldsGolden(t *testing.T) {
	r, _ := identityRenderer(t, "../derive/testdata/caller-identity")
	const id = "host-b/gate-01"
	inst := *r.programByID(id)
	node, _ := r.Data.Resolved.Node("host-b", 0)
	node.Dirs.Container = "/srv/docker"
	node.Accounts = map[string]inventory.Account{
		"example-default": {UID: 1001}, "example-override": {UID: 1002, GID: new(1003)},
	}
	docker := confgen.Container{Defaults: map[string]any{"image": "registry.example.com/example:default"}, Superuser: "it changes its user"}
	expected := map[string][]byte{}
	for _, tc := range []struct {
		name   string
		deploy map[string]any
	}{
		{"fallbacks", nil},
		{"defaults", map[string]any{
			"dir": "/srv/example-default", "container_name": "example-default", "hostname": "default.example.com",
			"image": "registry.example.com/example:default", "account": "example-default",
			"dns": []any{"192.0.2.53"}, "volumes": []any{map[string]any{"source": "/srv/example-default/data", "target": "/data"}},
		}},
		{"overrides", map[string]any{
			"dir": "/srv/example-override", "container_name": "example-override", "hostname": "override.example.com",
			"image": "registry.example.com/example:override", "account": "example-override",
			"dns": []any{"198.51.100.53"}, "volumes": []any{map[string]any{"source": "/srv/example-override/data", "target": "/data"}},
		}},
	} {
		switch tc.name {
		case "defaults":
			docker.Defaults = tc.deploy
		case "overrides":
			inst.Deploy = tc.deploy
		}
		var manifest bundle.Manifest
		if err := r.containerFor(id, inst, node, docker, &manifest); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		c := manifest.Container
		if c == nil || c.Image == "" {
			t.Fatalf("%s did not resolve a container image", tc.name)
		}
		data, err := json.MarshalIndent(c, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		expected[tc.name+".golden"] = append(data, '\n')
	}
	golden.CheckDir(t, "testdata/compose-fields", expected, *updateComposeFields)
}

// external is read as a flag, and refused where it would hide a source the
// instance's own mnt/ already holds.
func TestComposeVolumes_External(t *testing.T) {
	r, _ := identityRenderer(t, "../derive/testdata/caller-identity")
	const id = "host-b/gate-01"
	inst := *r.programByID(id)
	node, _ := r.Data.Resolved.Node("host-b", 0)
	node.Dirs.Container = "/srv/docker"
	for _, tc := range []struct {
		name    string
		volume  map[string]any
		wantErr string
	}{
		{"shared", map[string]any{"source": "/shared/media", "target": "/media", "external": true}, ""},
		{"not a flag", map[string]any{"source": "/shared/media", "target": "/media", "external": "yes"}, "external: yes is not true or false"},
		{"inside mnt", map[string]any{"source": "/srv/example/mnt/data", "target": "/data", "external": true}, "is inside host directory /srv/example/mnt"},
	} {
		docker := confgen.Container{Defaults: map[string]any{"image": "example:1", "dir": "/srv/example", "volumes": []any{tc.volume}}}
		var manifest bundle.Manifest
		err := r.containerFor(id, inst, node, docker, &manifest)
		if tc.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("%s: got %v, want %q", tc.name, err, tc.wantErr)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if ms := manifest.Container.Mounts; len(ms) != 1 || !ms[0].External {
			t.Errorf("%s: mounts %+v", tc.name, ms)
		}
	}
}

// A file copied to the machine carries its external mark into the manifest,
// whether rhumb or the service writes the compose file.
func TestHostFiles_External(t *testing.T) {
	r, _ := identityRenderer(t, "../derive/testdata/caller-identity")
	const id = "host-b/gate-01"
	inst := *r.programByID(id)
	inst.Deploy = nil
	node, _ := r.Data.Resolved.Node("host-b", 0)
	node.Dirs.Container = "/srv/docker"
	for _, tc := range []struct {
		name, host, place string
		external, want    bool
		wantErr           string
	}{
		{name: "marked", host: "/srv/www", external: true, place: "/srv/www/page", want: true},
		{name: "unmarked", host: "/srv/www", place: "/srv/www/page"},
		{name: "placed nowhere", host: `{{ "" }}`, external: true},
		{name: "inside mnt", host: "/srv/example/mnt/www", external: true, wantErr: "files.page: external host path /srv/example/mnt/www/page is inside host directory /srv/example/mnt"},
		{name: "relative inside mnt", host: "mnt/www", external: true, wantErr: "is inside host directory /srv/example/mnt"},
	} {
		for _, own := range []bool{false, true} {
			docker := confgen.Container{
				Defaults: map[string]any{"dir": "/srv/example"},
				Files:    map[string]confgen.ContainerFile{"page": {Host: tc.host, External: tc.external}},
			}
			manifest := bundle.Manifest{Files: []bundle.File{{Path: "page"}}}
			if own {
				docker.Compose = "own.yaml"
				manifest.Files = append(manifest.Files, bundle.File{Path: "own.yaml"})
			} else {
				docker.Defaults["image"] = "example:1"
			}
			err := r.containerFor(id, inst, node, docker, &manifest)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("%s, own compose %v: got %v, want %q", tc.name, own, err, tc.wantErr)
				}
				continue
			}
			if err != nil {
				t.Fatalf("%s, own compose %v: %v", tc.name, own, err)
			}
			if f := manifest.Files[0]; f.Place != tc.place || f.External != tc.want {
				t.Errorf("%s, own compose %v: %+v", tc.name, own, f)
			}
		}
	}
}

// A declaration reaches the manifest with its paths resolved, and an empty
// one stays distinct from none.
func TestComposeStorage(t *testing.T) {
	r, _ := identityRenderer(t, "../derive/testdata/caller-identity")
	const id = "host-b/gate-01"
	inst := *r.programByID(id)
	inst.Deploy = nil
	node, _ := r.Data.Resolved.Node("host-b", 0)
	node.Dirs.Container = "/srv/docker"
	for _, tc := range []struct {
		name     string
		declared *confgen.ComposeStorage
		want     string
		wantErr  string
	}{
		{name: "none"},
		{name: "empty", declared: &confgen.ComposeStorage{External: []string{}}, want: "  compose_storage:\n    external: []\n"},
		{name: "paths", declared: &confgen.ComposeStorage{External: []string{`{{ "/srv/www/" }}`, `{{ "" }}`, "/srv/example/mnt-other"}},
			want: "  compose_storage:\n    external:\n      - /srv/www\n      - /srv/example/mnt-other\n"},
		{name: "relative", declared: &confgen.ComposeStorage{External: []string{"www"}}, wantErr: `compose_storage.external[0]: host path "www" is not absolute`},
		{name: "inside mnt", declared: &confgen.ComposeStorage{External: []string{"/srv/www", "/srv/example/mnt/data"}}, wantErr: "compose_storage.external[1]: external host path /srv/example/mnt/data is inside host directory /srv/example/mnt"},
		{name: "mnt through dots", declared: &confgen.ComposeStorage{External: []string{"/srv/www/../example/mnt"}}, wantErr: "is inside host directory /srv/example/mnt"},
	} {
		docker := confgen.Container{Compose: "own.yaml", ComposeStorage: tc.declared, Defaults: map[string]any{"dir": "/srv/example"}}
		manifest := bundle.Manifest{Files: []bundle.File{{Path: "own.yaml"}}}
		err := r.containerFor(id, inst, node, docker, &manifest)
		if tc.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("%s: got %v, want %q", tc.name, err, tc.wantErr)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		data, err := bundle.Encode(manifest)
		if err != nil {
			t.Fatal(err)
		}
		if got := string(data); !strings.Contains(got, tc.want) || (tc.want == "") == strings.Contains(got, "compose_storage") {
			t.Errorf("%s: want %q in\n%s", tc.name, tc.want, got)
		}
	}
}
