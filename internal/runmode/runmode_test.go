package runmode

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestRunmodeHasNoRhumbDependencies(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v: %s", err, out)
	}
	for dep := range strings.FieldsSeq(string(out)) {
		if strings.HasPrefix(dep, "github.com/d0u9/rhumb/") && dep != "github.com/d0u9/rhumb/internal/runmode" {
			t.Errorf("runmode imports %s", dep)
		}
	}
}

func TestOf(t *testing.T) {
	for _, tc := range []struct {
		name    string
		written map[string]any
		mode    Mode
		want    string
	}{
		{"nothing", map[string]any{"dir": "/srv/example"}, Mode{}, ""},
		{"all", map[string]any{"start": "manual", "restart": "never", "stop_timeout": "2m"}, Mode{"manual", "never", "2m"}, ""},
		{"a runtime's own word", map[string]any{"restart": "unless-stopped"}, Mode{}, `restart: "unless-stopped" is not always, on-failure or never`},
		{"another start", map[string]any{"start": "reboot"}, Mode{}, `start: "reboot" is not boot, login or manual`},
		{"no unit", map[string]any{"stop_timeout": "30"}, Mode{}, "stop_timeout: "},
		{"a number", map[string]any{"stop_timeout": 30}, Mode{}, "stop_timeout: 30 is not a string"},
		{"part of a second", map[string]any{"stop_timeout": "1500ms"}, Mode{}, "whole seconds"},
		{"no time", map[string]any{"stop_timeout": "0s"}, Mode{}, "whole seconds"},
		{"empty", map[string]any{"start": ""}, Mode{}, "is not a string"},
	} {
		got, err := Of(tc.written)
		if tc.want == "" && (err != nil || got != tc.mode) || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: got %+v, %v", tc.name, got, err)
		}
	}
}

func TestOverAndDefaults(t *testing.T) {
	got := Mode{Restart: "never"}.Over(Mode{Start: "manual", Restart: "always", StopTimeout: "10s"})
	if got != (Mode{"manual", "never", "10s"}) {
		t.Errorf("got %+v", got)
	}
	if (Mode{}).RestartOr() != "always" || (Mode{}).StopSeconds() != 90 || (Mode{StopTimeout: "2m"}).StopSeconds() != 120 || (Mode{}).Manual() {
		t.Error("defaults")
	}
	if !slices.Equal(Keys(), []string{"start", "restart", "stop_timeout"}) {
		t.Errorf("keys %v", Keys())
	}
}
