package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/internal/runmode"
)

// An instance's deploy is laid over what its service writes, key by key, and
// what neither writes stays out of the manifest.
func TestRunModeOfAnInstance(t *testing.T) {
	const host = "host: {binary: {name: app, path: /app}, command: [/app]}\n"
	const scheduled = "host: {binary: {name: app, path: /app}, command: [/app], schedule: daily}\n"
	own := "container: {compose: tools/run.sh}\n"
	for _, tc := range []struct {
		name, deployment, instance string
		want                       runmode.Mode
		refused                    string
	}{
		{"nothing", host, "", runmode.Mode{}, ""},
		{"a service's", "start: manual\nstop_timeout: 10s\n" + host, "", runmode.Mode{Start: "manual", StopTimeout: "10s"}, ""},
		{"an instance's over it", "start: manual\nstop_timeout: 10s\n" + host, "{start: boot, restart: never}", runmode.Mode{Start: "boot", Restart: "never", StopTimeout: "10s"}, ""},
		{"a schedule beside a container", "restart: always\nstop_timeout: 10s\n" + scheduled + "container: {}\n", "", runmode.Mode{StopTimeout: "10s"}, ""},
		{"a schedule's own", "restart: always\n" + scheduled + "container: {}\n", "{restart: never}", runmode.Mode{Restart: "never"}, ""},
		{"beside its own compose file", "start: boot\nrestart: always\n" + host + own, "runtime: docker", runmode.Mode{}, ""},
		{"its own compose file, by hand", "start: manual\n" + own, "runtime: docker", runmode.Mode{Start: "manual"}, ""},
		{"its own compose file, by hand here", own, "runtime: docker, {start: manual}", runmode.Mode{Start: "manual"}, ""},
		{"its own compose file, at boot", own, "runtime: docker, {start: boot}", runmode.Mode{}, "deploy.start: the service writes its own compose file"},
		{"its own compose file, restarted", own, "runtime: docker, {restart: always}", runmode.Mode{}, "deploy.restart: the service writes its own compose file"},
	} {
		root := treeRoot(t, treeContainer).RootPath
		deploy, inContainer := strings.CutPrefix(tc.instance, "runtime: docker")
		deploy = strings.TrimPrefix(deploy, ", ")
		node := "id: srv\nhost: host-a\n"
		if inContainer {
			node += "runtime: docker\n"
		}
		node += "instances:\n  - id: app-01\n    service: app\n"
		if deploy != "" {
			node += "    deploy: " + deploy + "\n"
		}
		for name, body := range map[string]string{"services/app/deploy.yaml": tc.deployment, "nodes/srv.yaml": node} {
			if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		l, err := Load(root)
		if err != nil || len(l.Problems) > 0 {
			t.Fatal(tc.name, err, l.Problems)
		}
		r := Renderer{Data: l, RootPath: root}
		if tc.refused != "" {
			if _, err := r.RenderAll([]string{"srv/app-01"}); err == nil || !strings.Contains(err.Error(), tc.refused) {
				t.Errorf("%s: %v, want %q", tc.name, err, tc.refused)
			}
			continue
		}
		if got := onlyManifest(t, r, "srv/app-01").Mode; got != tc.want {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

// A device writes how a profile's program is kept running, as an instance does.
func TestRunModeOfAProfile(t *testing.T) {
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../examples/conf")); err != nil {
		t.Fatal(err)
	}
	node := filepath.Join(root, "nodes/clients/laptop.yaml")
	matches, _ := filepath.Glob(filepath.Join(root, "nodes/*/laptop.yaml"))
	if len(matches) == 1 {
		node = matches[0]
	}
	data, err := os.ReadFile(node)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(data), "runs: sslocal\n", "runs: sslocal\n    deploy: {start: manual}\n", 1)
	if text == string(data) {
		t.Fatal("no profile runs sslocal")
	}
	if err := os.WriteFile(node, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := Load(root)
	if err != nil || len(l.Problems) > 0 {
		t.Fatal(err, l.Problems)
	}
	r := Renderer{Data: l, RootPath: root}
	ref, err := r.findTarget("laptop-browser")
	if err != nil {
		t.Fatal(err)
	}
	man, err := r.manifestFor("laptop-browser", ref, []artefact{{Output: "config.json"}})
	if err != nil || man.Start != "manual" {
		t.Errorf("%+v, %v", man, err)
	}
}
