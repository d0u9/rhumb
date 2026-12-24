package deploy

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/d0u9/rhumb/internal/hostprogram"
)

// goSource is a Go main package built into the bundle.
type goSource struct{ carried }

func (goSource) name() string { return hostprogram.SourceGo }

func (g goSource) forDownload(mode string) (binarySource, error) {
	if mode != DownloadBuild {
		return nil, fmt.Errorf("%s source needs --download build or a prebuilt binary", hostprogram.SourceGo)
	}
	return g, nil
}

func (goSource) check(_ hostprogram.Service, platform string, opt Options) error {
	goos, goarch, _ := strings.Cut(platform, "/")
	if !labelWord.MatchString(goos) || !labelWord.MatchString(goarch) {
		return fmt.Errorf("Go build needs platform GOOS/GOARCH, got %q", platform)
	}
	if !filepath.IsAbs(opt.GoToolchain) {
		return fmt.Errorf("Go build needs an absolute path to a Go SDK executable; give --go-toolchain")
	}
	return nil
}

func (goSource) describe(svc hostprogram.Service) string {
	return goRef(svc.Binary.Sources) + " built into the bundle"
}

// artifact builds the program and carries it gzip-compressed; ctl install
// unpacks it.
func (goSource) artifact(svc hostprogram.Service, platform string, opt Options, work string, _ *releaseResolver) (string, error) {
	binary, err := goBuild(svc.Binary.Sources, platform, opt, work)
	if err != nil {
		return "", err
	}
	name := filepath.Join(work, svc.Binary.Name+".gz")
	return name, gzipBinary(binary, name)
}

func (goSource) machineTools(hostprogram.Service) []machineTool {
	return []machineTool{{"gzip", `[ -f "$INPUT/bin/$NAME.gz" ]`}}
}

func goRef(s hostprogram.Sources) string { return s.Go.Package + "@" + s.Go.Version }

func goBuild(s hostprogram.Sources, platform string, opt Options, work string) (string, error) {
	goos, goarch, _ := strings.Cut(platform, "/")
	tool := opt.GoToolchain
	settings, err := goModuleEnv(tool, work)
	if err != nil {
		return "", err
	}
	cmd := exec.Command(tool, "install", "-trimpath", "-ldflags=-s -w", goRef(s))
	cmd.Dir = work
	for _, name := range hostprogram.GoSettings {
		// Empty is the toolchain's default.
		settings = append(settings, name+"="+s.Go.Settings[name])
	}
	cmd.Env = append(append(os.Environ(), settings...), "GOENV=off", "GOWORK=off", "GOFLAGS=", "GOTOOLCHAIN=local", "GO111MODULE=on",
		"GOPATH="+work, "GOBIN=", "GOEXPERIMENT=", "GOFIPS140=", "CGO_ENABLED=0", "GOOS="+goos, "GOARCH="+goarch)
	if output, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("building %s for %s: %w\n%s", goRef(s), platform, err, output)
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

func gzipBinary(from, to string) error {
	input, err := os.Open(from)
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := os.Create(to)
	if err != nil {
		return err
	}
	encoder := gzip.NewWriter(output)
	_, copyErr := io.Copy(encoder, input)
	closeErr := encoder.Close()
	fileErr := output.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	return fileErr
}

func (goSource) tool(b hostprogram.Binary, platform string, opt Options, work string, _ *releaseResolver) (string, error) {
	return goBuild(b.Sources, platform, opt, work)
}

func (goSource) pinned(b hostprogram.Binary) bool {
	return b.Go.Version != "latest" && strings.HasPrefix(b.Go.Version, "v")
}
