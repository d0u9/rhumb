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
	const hooked = "host: {binary: {name: app, path: /app}, command: [/app], hooks: {start: [/up]}}\n"
	own := "container: {compose: tools/run.sh}\n"
	for _, tc := range []struct {
		name, deployment, instance string
		want                       runmode.Mode
		refused                    string
	}{
		{"nothing", host, "", runmode.Mode{}, ""},
		{"a service's", "start: manual\nstop_timeout: 10s\n" + host, "", runmode.Mode{Start: "manual", StopTimeout: "10s"}, ""},
		{"an instance's over it", "start: manual\nstop_timeout: 10s\n" + host, "{start: boot, restart: never}", runmode.Mode{Start: "boot", Restart: "never", StopTimeout: "10s"}, ""},
		{"a schedule of its own beside a restart", "restart: always\n" + host, "{schedule: {every: 1h}}", runmode.Mode{}, "one with a schedule runs again at its next time"},
		{"a schedule of its own beside hooks", hooked, "{schedule: {every: 1h}}", runmode.Mode{}, "hooks and schedule exclude each other"},
		{"its own compose file on a schedule", "start: boot\nstop_timeout: 10s\nschedule: {every: 1h}\ncontainer: {compose: tools/run.sh, run: tools/run.sh}\n", "runtime: docker, {stop_timeout: 20s}", runmode.Mode{Start: "boot", StopTimeout: "20s"}, ""},
		{"its own compose file on a schedule of nothing", "schedule: {every: 1h}\n" + own, "runtime: docker", runmode.Mode{}, "run has to name the script"},
		{"its own compose file with nothing to run it", "container: {compose: tools/run.sh, run: tools/run.sh}\n", "runtime: docker", runmode.Mode{}, "there is no schedule"},
		{"beside its own compose file", "start: boot\nrestart: always\n" + host + own, "runtime: docker", runmode.Mode{}, ""},
		{"its own compose file, by hand", "start: manual\n" + own, "runtime: docker", runmode.Mode{Start: "manual"}, ""},
		{"its own compose file, by hand here", own, "runtime: docker, {start: manual}", runmode.Mode{Start: "manual"}, ""},
		{"its own compose file, at boot", own, "runtime: docker, {start: boot}", runmode.Mode{}, "deploy.start: the service writes its own compose file"},
		{"its own compose file, restarted", own, "runtime: docker, {restart: always}", runmode.Mode{}, "deploy.restart: the service writes its own compose file"},
	} {
		root := treeRoot(t, treeContainer).RootPath
		deploy, inContainer := strings.CutPrefix(tc.instance, "runtime: docker")
		deploy = strings.TrimPrefix(deploy, ", ")
		node := "id: srv\nhost: host-a\ndirs: {container: /srv/docker}\n"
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

// A device writes how a profile's program is kept running and whom it runs as, as an
// instance does.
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
	text := strings.Replace(string(data), "runs: sslocal\n", "runs: sslocal\n    deploy: {start: manual, account: svc}\n", 1)
	if text == string(data) {
		t.Fatal("no profile runs sslocal")
	}
	if err := os.WriteFile(node, []byte(text+"\naccounts: {svc: {uid: 1001}}\n"), 0o600); err != nil {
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
	if err != nil || man.Start != "manual" || man.Account != "svc" || man.Accounts["svc"].UID != 1001 {
		t.Errorf("%+v, %v", man, err)
	}
}

// An instance replaces the schedule of its service whole, so that no time or day
// of the one is left in the other.
func TestScheduleOfAnInstance(t *testing.T) {
	const host = "host: {binary: {name: app, path: /app}, command: [/app]}\n"
	for _, tc := range []struct{ service, deploy, want string }{
		{"", "{}", ""},
		{"schedule: {at: [\"03:00\"], weekdays: [mon], catch_up: true}\n", "{}", "at 03:00 on mon"},
		{"schedule: {at: [\"03:00\"], weekdays: [mon], catch_up: true}\n", "{schedule: {every: 2h}}", "every 2h"},
	} {
		root := treeRoot(t, treeContainer).RootPath
		node := "id: srv\nhost: host-a\ndirs: {container: /srv/docker}\ninstances:\n  - id: app-01\n    service: app\n    deploy: " + tc.deploy + "\n"
		for name, body := range map[string]string{"services/app/deploy.yaml": tc.service + host, "nodes/srv.yaml": node} {
			if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		l, err := Load(root)
		if err != nil || len(l.Problems) > 0 {
			t.Fatal(err, l.Problems)
		}
		got := onlyManifest(t, Renderer{Data: l, RootPath: root}, "srv/app-01").Schedule
		if got == nil {
			if tc.want != "" {
				t.Errorf("%q over %q: no schedule", tc.deploy, tc.service)
			}
			continue
		}
		if got.String() != tc.want || got.CatchUp != (tc.deploy == "{}") {
			t.Errorf("%q over %q: %+v", tc.deploy, tc.service, got)
		}
	}
}
