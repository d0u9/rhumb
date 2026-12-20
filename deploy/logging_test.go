package deploy

import (
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/logging"
	"gopkg.in/yaml.v3"
)

func TestComposeLogging(t *testing.T) {
	m, err := bundle.Read(writeDockerExport(t))
	if err != nil {
		t.Fatal(err)
	}
	m.Container.Check = []string{"example", "check"}
	for name, render := range map[string]func() ([]byte, error){
		"compose":       func() ([]byte, error) { return Compose(m) },
		"check compose": func() ([]byte, error) { return CheckCompose(m, "/srv/docker/app/.stage") },
	} {
		m.Container.Logging = nil
		out, err := render()
		if err != nil || strings.Contains(string(out), "logging:") {
			t.Fatalf("%s: %s, %v", name, out, err)
		}
		m.Container.Logging = &logging.Logging{Driver: "example", Options: map[string]string{"tag": "$EXAMPLE", "max-file": "3"}}
		out, err = render()
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Services map[string]struct{ Logging *logging.Logging }
		}
		if err := yaml.Unmarshal(out, &doc); err != nil {
			t.Fatal(err)
		}
		if len(doc.Services) != 1 {
			t.Fatalf("%s: expected one service", name)
		}
		for _, service := range doc.Services {
			got := service.Logging
			if got == nil || got.Driver != "example" || got.Options["tag"] != "$$EXAMPLE" || got.Options["max-file"] != "3" || !strings.Contains(string(out), `max-file: "3"`) {
				t.Fatalf("%s: unexpected logging: %s", name, out)
			}
		}
		if m.Container.Logging.Options["tag"] != "$EXAMPLE" {
			t.Fatal("modified manifest")
		}
	}
}
