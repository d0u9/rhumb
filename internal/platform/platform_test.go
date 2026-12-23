package platform

import (
	"os/exec"
	"strings"
	"testing"
)

func TestPlatformHasNoRhumbDependencies(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v: %s", err, out)
	}
	for dep := range strings.FieldsSeq(string(out)) {
		if strings.HasPrefix(dep, "github.com/d0u9/rhumb/") && dep != "github.com/d0u9/rhumb/internal/platform" {
			t.Errorf("platform imports %s", dep)
		}
	}
}

// Whatever the toolchain in use can build for is a platform.
func TestCheck_KnowsTheToolchainsPlatforms(t *testing.T) {
	out, err := exec.Command("go", "tool", "dist", "list").Output()
	if err != nil {
		t.Fatal(err)
	}
	for platform := range strings.FieldsSeq(string(out)) {
		if err := Check(platform); err != nil {
			t.Error(err)
		}
	}
}

func TestCheck_RefusesWhatIsNoPlatform(t *testing.T) {
	for _, platform := range []string{"", "linux", "linux/", "/amd64", "linux/x86_64", "macos/arm64", "linux/arm/v7", "Linux/amd64"} {
		if Check(platform) == nil {
			t.Errorf("accepted %q", platform)
		}
	}
}

func TestServiceManager(t *testing.T) {
	for _, tc := range []struct{ platform, written, want, err string }{
		{"linux/arm64", "", Systemd, ""},
		{"darwin/amd64", "", Launchd, ""},
		{"linux/amd64", Systemd, Systemd, ""},
		{"darwin/arm64", Systemd, "", "service_manager systemd does not run on platform darwin/arm64"},
		{"linux/amd64", "example-init", "", `service_manager "example-init" is not one of launchd, systemd`},
		{"windows/amd64", "", "", "platform windows/amd64 has no service manager"},
	} {
		got, err := ServiceManager(tc.platform, tc.written)
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%s %s: got %v, want %q", tc.platform, tc.written, err, tc.err)
			}
		} else if err != nil || got != tc.want {
			t.Errorf("%s %s: got %q, %v", tc.platform, tc.written, got, err)
		}
	}
	if err := CheckServiceManager("", Launchd); err != nil {
		t.Error("a node without a platform may name its manager:", err)
	}
}
