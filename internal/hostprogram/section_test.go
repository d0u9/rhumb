package hostprogram

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const sectionText = `
binary: {name: app, package: app}
packages: {app: {apt: {name: app, version: "1"}}}
command: ["{bin}/app"]
hooks: {start: [/bin/up]}
platforms:
  darwin:
    binary: {name: app, path: /opt/app}
    packages: {}
    hooks: {start: []}
  darwin/amd64:
    binary: {name: app, path: /usr/local/app}
`

func parseSection(t *testing.T, text string) Section {
	t.Helper()
	var s Section
	if err := yaml.Unmarshal([]byte(text), &s); err != nil {
		t.Fatal(err)
	}
	return s
}

// A platform replaces whole fields, an empty one too, and leaves the others.
func TestSectionFor(t *testing.T) {
	s := parseSection(t, sectionText)
	for _, tc := range []struct {
		platform, path string
		packages       int
		hooks          int
	}{
		{"linux/amd64", "", 1, 1}, {"darwin/arm64", "/opt/app", 0, 0}, {"darwin/amd64", "/usr/local/app", 0, 0},
	} {
		p, err := s.For(tc.platform)
		if err != nil {
			t.Fatal(err)
		}
		if p.Binary.Path != tc.path || len(p.Packages) != tc.packages || len(p.Hooks.Start) != tc.hooks || len(p.Command) != 1 || (p.Binary.Package == "") != (tc.path != "") {
			t.Errorf("%s: %+v", tc.platform, p)
		}
	}
	if _, err := s.For(""); err == nil || !strings.Contains(err.Error(), "the node writes no platform") {
		t.Errorf("no platform: %v", err)
	}
	if _, err := (Section{Program: s.Program}).For(""); err != nil {
		t.Errorf("a program that is the same everywhere: %v", err)
	}
}

func TestSectionCheck(t *testing.T) {
	for change, want := range map[string]string{
		"":                            "",
		"darwin/amd64|darwn":          "platforms.darwn: not a system",
		"darwin/amd64|linux/x86":      "platforms.linux/x86: not a system",
		"path: /opt/app|package: app": "platforms.darwin: ",
		"{start: []}|{start: [up]}":   `platforms.darwin: hooks.start: program "up" is not a path`,
	} {
		from, to, _ := strings.Cut(change, "|")
		err := parseSection(t, strings.Replace(sectionText, from, to, 1)).CheckWritten()
		if (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", change, err, want)
		}
	}
	if err := parseSection(t, sectionText).CheckScheduled(); err == nil {
		t.Error("hooks of the common program go with a schedule")
	}
}
