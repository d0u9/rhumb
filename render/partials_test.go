package render

import (
	"strings"
	"testing"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/diag"
)

const sharedPartial = `{{ define "accounts" }}{{ toYAML (dict "alice" 443 "bob" 9007199254740993) }}{{ end }}
{{ define "greeting" }}hello {{ (instance).id }}{{ end }}
`

func partialInput(t *testing.T, template string) Input {
	t.Helper()
	partials, problems := ParseService(
		[]Source{{Name: "services/app/partials/shared.tmpl", Text: sharedPartial}},
		[]Source{{Name: "services/app/app.tmpl", Text: `{{ template "accounts" . }}{{ template "greeting" . }}`}},
	)
	if len(problems) != 0 {
		t.Fatalf("ParseService: %v", problems)
	}
	return Input{
		Target:          Target{Service: "app", Instance: "node-1/app"},
		Template:        template,
		Partials:        partials,
		DefaultsKind:    confgen.DefaultsDocument,
		InstanceContext: InstanceContext{Instance: map[string]any{"id": "app"}},
	}
}

// Two templates calling one shared define render it the same way, with the
// render context of whichever template runs it.
func TestRender_PartialSharedBetweenTemplates(t *testing.T) {
	var outs []string
	for _, template := range []string{`a: {{ template "greeting" . }}`, `b: {{ include "greeting" . }}`} {
		out, err := Render(partialInput(t, template))
		if err != nil {
			t.Fatalf("Render: %v", err)
		}
		outs = append(outs, string(out[3:]))
	}
	if outs[0] != "hello app" || outs[1] != outs[0] {
		t.Fatalf("outs = %q, want both %q", outs, "hello app")
	}
}

// Data built in a define comes back through include and fromYAML with the
// types the render context has: an integer stays an int, exactly.
func TestRender_IncludeFromYAMLRoundTripsADict(t *testing.T) {
	template := `{{ $a := fromYAML (include "accounts" .) }}{{ if eq $a.alice 443 }}{{ printf "%d %d" $a.alice $a.bob }}{{ end }}`
	out, err := Render(partialInput(t, template))
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if string(out) != "443 9007199254740993" {
		t.Fatalf("out = %q", out)
	}
}

// A define including itself fails at the depth limit instead of exhausting
// the stack.
func TestRender_IncludeRecursionFails(t *testing.T) {
	_, err := Render(Input{
		Target:       Target{Service: "app", Instance: "node-1/app"},
		Template:     `{{ define "loop" }}{{ include "loop" . }}{{ end }}{{ include "loop" . }}`,
		DefaultsKind: confgen.DefaultsDocument,
	})
	if err == nil || !strings.Contains(err.Error(), "nested more than 1000 deep") {
		t.Fatalf("err = %v, want the depth limit", err)
	}
}

func TestParseService(t *testing.T) {
	const partial = "services/app/partials/a.tmpl"
	const other = "services/app/partials/b.tmpl"
	const tmpl = "services/app/app.tmpl"
	for _, tc := range []struct {
		name               string
		partials, template string
		want               string
	}{
		{"clean", `{{ define "x" }}{{ template "y" . }}{{ end }}{{ define "y" }}y{{ end }}`, `{{ include "x" . }}`, ""},
		{"partial will not parse", `{{ define "x" }}{{ end`, `{{ template "x" . }}`, partial + ":1: unclosed action"},
		{"output outside a define", `{{ define "x" }}{{ end }}stray`, `{{ template "x" . }}`, partial + ": writes output outside a define"},
		{"define in two partials", `{{ define "x" }}{{ end }}|{{ define "x" }}{{ end }}`, `{{ template "x" . }}`, other + `: define "x" is also in ` + partial},
		{"define also in the template", `{{ define "x" }}{{ end }}`, `{{ define "x" }}{{ end }}{{ template "x" . }}`, tmpl + `: define "x" is also in ` + partial},
		{"template will not parse", `{{ define "x" }}{{ end }}`, `{{ template "x" . `, tmpl + ":1: unclosed action"},
		{"call naming no define", `{{ define "x" }}{{ template "z" . }}{{ end }}`, `{{ template "x" . }}`, partial + `:1:28: calls "z", which no define names`},
		{"include name not literal", `{{ define "x" }}{{ end }}`, `{{ template "x" . }}{{ $n := "x" }}{{ include $n . }}`, tmpl + ":1:38: include names its define with a literal string"},
		{"reached inside branches and pipelines", `{{ define "a" }}{{ end }}{{ define "b" }}{{ end }}{{ define "c" }}{{ end }}{{ define "d" }}{{ end }}{{ define "e" }}{{ end }}`,
			`{{ if . }}{{ template "a" . }}{{ else }}{{ . | include "b" }}{{ end }}{{ range . }}{{ printf "%s" (include "c" .) }}{{ end }}{{ with . }}{{ else }}{{ template "d" }}{{ end }}{{ block "own" . }}{{ template "e" . }}{{ end }}`, ""},
		{"define reached from no template", `{{ define "x" }}{{ end }}{{ define "unused" }}{{ template "unused" . }}{{ end }}`, `{{ template "x" . }}`, partial + `: define "unused" is reached from no template`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sources []Source
			for i, text := range strings.Split(tc.partials, "|") {
				sources = append(sources, Source{Name: []string{partial, other}[i], Text: text})
			}
			_, problems := ParseService(sources, []Source{{Name: tmpl, Text: tc.template}})
			var got []string
			for _, p := range problems {
				if p.Kind != diag.Template {
					t.Errorf("%s: kind %v, want diag.Template", p.Message, p.Kind)
				}
				got = append(got, p.Message)
			}
			if tc.want == "" && len(got) != 0 || tc.want != "" && (len(got) != 1 || !strings.HasPrefix(got[0], tc.want)) {
				t.Fatalf("problems = %q, want %q", got, tc.want)
			}
		})
	}
}

// A template's own define named as a partial's is refused when rendering
// too, not only by ParseService: text/template would let one replace the
// other.
func TestRender_RefusesADefineAPartialAlsoDeclares(t *testing.T) {
	_, err := Render(partialInput(t, `{{ define "greeting" }}mine{{ end }}{{ template "greeting" . }}`))
	if err == nil || !strings.Contains(err.Error(), `define "greeting" is also in services/app/partials/shared.tmpl`) {
		t.Fatalf("err = %v", err)
	}
}
