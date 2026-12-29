package render

import (
	"strings"
	"testing"

	"github.com/d0u9/rhumb/confgen"
)

func TestRender_Listen(t *testing.T) {
	in := Input{Template: `{{ range listen "web" }}{{ . }};{{ end }}`, DefaultsKind: confgen.DefaultsDocument,
		InstanceContext: InstanceContext{Listen: map[string][]string{"web": {"127.0.0.1", "192.0.2.10"}}}}
	if got, err := Render(in); err != nil || strings.TrimSpace(string(got)) != "127.0.0.1;192.0.2.10;" {
		t.Errorf("got %q, %v", got, err)
	}
	in.Template = `{{ listen "wbe" }}`
	if _, err := Render(in); err == nil || !strings.Contains(err.Error(), "has no such port") {
		t.Errorf("a port it does not have: %v", err)
	}
}
