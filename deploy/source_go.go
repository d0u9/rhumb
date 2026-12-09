package deploy

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// GoSource is a main package and the version selected for a bundle.
type GoSource struct {
	Package string `yaml:"package"`
	Version string `yaml:"version"`
}

type goBuilder struct{}

func (goBuilder) check(s Sources, platform string, opt Options) error {
	goos, goarch, _ := strings.Cut(platform, "/")
	if !labelWord.MatchString(goos) || !labelWord.MatchString(goarch) {
		return fmt.Errorf("Go build needs platform GOOS/GOARCH, got %q", platform)
	}
	if !filepath.IsAbs(goToolchain(opt)) {
		return fmt.Errorf("Go build needs an absolute path to a Go SDK executable in --go-toolchain or RHUMB_GO_TOOLCHAIN")
	}
	return nil
}

func (goBuilder) describe(s Sources) string { return s.Go.Package + "@" + s.Go.Version }

func goToolchain(opt Options) string {
	if opt.GoToolchain != "" {
		return opt.GoToolchain
	}
	return os.Getenv("RHUMB_GO_TOOLCHAIN")
}

func (b goBuilder) build(s Sources, platform string, opt Options, work string) (string, error) {
	goos, goarch, _ := strings.Cut(platform, "/")
	tool := goToolchain(opt)
	settings, err := goModuleEnv(tool, work)
	if err != nil {
		return "", err
	}
	cmd := exec.Command(tool, "install", "-trimpath", "-ldflags=-s -w", b.describe(s))
	cmd.Dir = work
	cmd.Env = append(append(os.Environ(), settings...), "GOENV=off", "GOWORK=off", "GOFLAGS=", "GOTOOLCHAIN=local", "GO111MODULE=on",
		"GOPATH="+work, "GOBIN=", "CGO_ENABLED=0", "GOOS="+goos, "GOARCH="+goarch)
	if output, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("building %s for %s: %w\n%s", b.describe(s), platform, err, output)
	}
	bin := filepath.Join(work, "bin")
	if goos != runtime.GOOS || goarch != runtime.GOARCH {
		bin = filepath.Join(bin, goos+"_"+goarch)
	}
	entries, err := os.ReadDir(bin)
	if err != nil {
		return "", fmt.Errorf("reading Go build output: %w", err)
	}
	if len(entries) != 1 {
		return "", fmt.Errorf("expected one executable in Go build output")
	}
	info, err := entries[0].Info()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || info.Mode().Perm()&0o111 == 0 {
		return "", fmt.Errorf("Go build did not produce an executable")
	}
	return filepath.Join(bin, entries[0].Name()), nil
}

// goModuleEnv keeps the selected SDK's proxy and cache settings while
// isolating its install directory and build flags.
func goModuleEnv(tool, work string) ([]string, error) {
	cmd := exec.Command(tool, "env", "-json", "GOPROXY", "GOSUMDB", "GOPRIVATE", "GONOPROXY", "GONOSUMDB", "GOMODCACHE")
	cmd.Dir = work
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOTOOLCHAIN=local")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("reading Go module settings: %w", err)
	}
	var settings map[string]string
	if err := json.Unmarshal(out, &settings); err != nil {
		return nil, err
	}
	var env []string
	for name, value := range settings {
		env = append(env, name+"="+value)
	}
	return env, nil
}
