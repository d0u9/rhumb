package hostprogram

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestHostProgramDependencies(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v: %s", err, out)
	}
	allowed := []string{"hostprogram", "platform", "relpath", "releaseasset"}
	for dep := range strings.FieldsSeq(string(out)) {
		if name, ours := strings.CutPrefix(dep, "github.com/d0u9/rhumb/"); ours && !slices.Contains(allowed, strings.TrimPrefix(name, "internal/")) {
			t.Errorf("hostprogram imports %s", dep)
		}
	}
}

func TestServiceCheck(t *testing.T) {
	valid := func() Service {
		return Service{Program: Program{Binary: Binary{Name: "app", Sources: Sources{Path: "/app"}}, Command: []string{"/app"}}}
	}
	for _, tc := range []struct {
		name string
		edit func(*Service)
		want string
	}{
		{"valid", func(*Service) {}, ""},
		{"a Go setting", func(s *Service) {
			s.Binary.Sources = Sources{Go: &GoSource{Package: "example.test/a", Version: "v1", Settings: map[string]string{"GOARM": "6"}}}
		}, ""},
		{"a setting that is no architecture's", func(s *Service) {
			s.Binary.Sources = Sources{Go: &GoSource{Package: "example.test/a", Version: "v1", Settings: map[string]string{"GOFLAGS": "-x"}}}
		}, "go.settings.GOFLAGS: not one of GO386"},
		{"no source", func(s *Service) { s.Binary.Path = "" }, "binary writes 0 of release, go, package and path; it takes one"},
		{"two sources", func(s *Service) { s.Binary.Package = "app" }, "binary writes 2 of"},
		{"a certificate outside", func(s *Service) { s.SelfSigned = &SelfSigned{Cert: "../a", Key: "b"} }, "self_signed needs cert and key"},
		{"a tool without a source", func(s *Service) { s.Tools = []Binary{{Name: "helper"}} }, `tool "helper": binary writes 0`},
		{"a shipped path", func(s *Service) { s.Ships = []string{"a/b"} }, `bin/: "a/b" is not a file name`},
		{"an exposed path", func(s *Service) { s.Expose = []string{"a/b"} }, `invalid exposed command "a/b"`},
		{"an exposed name twice", func(s *Service) { s.Expose = []string{"up", "Up"} }, "up"},
		{"a shipped tool", func(s *Service) {
			s.Tools, s.Ships = []Binary{{Name: "helper", Sources: Sources{Path: "/helper"}}}, []string{"helper"}
		}, "bin/helper has the name of a program the bundle holds"},
		{"a shipped name of a release", func(s *Service) {
			s.Binary.Path, s.Binary.Release, s.Ships = "", &Release{URL: "app"}, []string{"App"}
		}, "bin/App has the name of a program the bundle holds"},
		// The program itself is elsewhere on the machine.
		{"a shipped name of a program at a path", func(s *Service) { s.Ships = []string{"app"} }, ""},
		{"a shipped name twice", func(s *Service) { s.Ships = []string{"Up", "up"} }, "bin/: "},
	} {
		s := valid()
		tc.edit(&s)
		err := s.Check()
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: got %v, want %q", tc.name, err, tc.want)
		}
	}
}
