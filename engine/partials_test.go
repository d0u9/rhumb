package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sharedLine = `{{ define "line" }}app {{ (instance).id }}{{ end }}`

// partialsRoot is a root of one service, app, writing a.txt and b.txt from
// templates sharing the define in partials/line.tmpl. edit replaces or adds
// files by path; an empty body removes one.
func partialsRoot(t *testing.T, edit map[string]string) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"nodes/node-a.yaml":               "id: node-a\ninstances:\n  - id: app\n    service: app\n",
		"services/app/confgen.yaml":       "auth: none\ndefaults: document\nfiles:\n  - {template: a.tmpl, output: a.txt}\n  - {template: b.tmpl, output: b.txt}\n",
		"services/app/a.tmpl":             `{{ template "line" . }}`,
		"services/app/b.tmpl":             `{{ include "line" . }}`,
		"services/app/partials/line.tmpl": sharedLine,
	}
	for path, content := range edit {
		files[path] = content
	}
	for path, content := range files {
		if content == "" {
			continue
		}
		path = filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func loadProblems(t *testing.T, root string) (Loaded, []string) {
	t.Helper()
	loaded, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	var messages []string
	for _, p := range loaded.Problems {
		messages = append(messages, p.Message)
	}
	return loaded, messages
}

// Every template of a service renders with its partials, and a partial is
// no output of its own. The render reads what Load read: a template
// changed on disk since is not seen.
func TestRenderTargetSharesPartials(t *testing.T) {
	root := partialsRoot(t, nil)
	loaded, problems := loadProblems(t, root)
	if len(problems) != 0 {
		t.Fatalf("problems %q", problems)
	}
	if err := os.WriteFile(filepath.Join(root, "services/app/a.tmpl"), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	files, err := Renderer{Data: loaded, RootPath: root}.RenderTarget("node-a/app")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || string(files[0].Bytes) != "app app" || string(files[1].Bytes) != "app app" {
		t.Fatalf("files = %+v, want a.txt and b.txt both %q", files, "app app")
	}
}

// Load checks every template a service has — its own with its partials,
// its deployment's and its exports' — and a service with a problem refuses
// to render, naming that problem rather than failing for another reason.
func TestLoadChecksEveryTemplate(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit map[string]string
		want string
	}{
		{"unreached define", map[string]string{"services/app/partials/line.tmpl": sharedLine + `{{ define "spare" }}{{ end }}`},
			`services/app/partials/line.tmpl: define "spare" is reached from no template`},
		{"missing template", map[string]string{"services/app/b.tmpl": ""},
			"services/app/b.tmpl: open: no such file or directory"},
		{"deployment template", map[string]string{
			"services/app/deploy/confgen.yaml": "defaults: document\nfiles:\n  - {template: run.tmpl, output: run.sh}\n",
			"services/app/deploy/run.tmpl":     `{{ template "line" . }}`,
		}, `services/app/deploy/run.tmpl:1:12: calls "line", which no define names`},
		{"export template", map[string]string{
			"services/app/exports/share/confgen.yaml": "defaults: document\ntemplate: share.tmpl\noutput: share.txt\n",
			"services/app/exports/share/share.tmpl":   "{{ end",
		}, "services/app/exports/share/share.tmpl:1: unclosed action"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := partialsRoot(t, tc.edit)
			loaded, problems := loadProblems(t, root)
			if len(problems) != 1 || problems[0] != tc.want {
				t.Fatalf("problems = %q, want %q", problems, tc.want)
			}
			_, err := Renderer{Data: loaded, RootPath: root}.RenderTarget("node-a/app")
			if err == nil || !strings.HasSuffix(err.Error(), tc.want) {
				t.Fatalf("RenderTarget = %v, want it refused naming %q", err, tc.want)
			}
		})
	}
}
