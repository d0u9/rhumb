package deploy

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/limits"
	"gopkg.in/yaml.v3"
)

// limitedExport is a host export whose manifest carries limits.
func limitedExport(t *testing.T, c goldenCase, limits string) string {
	t.Helper()
	src := goldenSrc(t, c)
	addLimits(t, src, limits)
	return src
}

func addLimits(t *testing.T, src, limits string) {
	t.Helper()
	file := filepath.Join(src, bundle.ManifestFile)
	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString("\nlimits: " + limits + "\n"); err != nil {
		t.Fatal(err)
	}
}

// Build and Describe refuse the same limits with the same words.
func assertLimitsRefused(t *testing.T, src string, opt Options, want string) {
	t.Helper()
	m, err := bundle.Read(src)
	if err != nil {
		t.Fatal(err)
	}
	buildErr := Build(src, filepath.Join(t.TempDir(), "bundle"), opt)
	if describeErr := Describe(m, opt).Err; buildErr == nil || !strings.Contains(buildErr.Error(), want) || fmt.Sprint(buildErr) != fmt.Sprint(describeErr) {
		t.Fatalf("Build=%v; Describe=%v; want %q", buildErr, describeErr, want)
	}
}

func TestLaunchdLimits(t *testing.T) {
	c := goldenCase{service: "example-path", platform: "darwin/arm64"}
	opt := goldenOptions(goldenDefs(t), c)
	assertLimitsRefused(t, limitedExport(t, c, "{memory: 1g, swap: 0, cpus: unlimited}"), opt, "limits memory, swap: launchd cannot limit a program")
	if err := Build(limitedExport(t, c, "{memory: unlimited, pids: unlimited}"), filepath.Join(t.TempDir(), "bundle"), opt); err != nil {
		t.Fatalf("unlimited needs nothing enforced: %v", err)
	}
}

func TestContainerLimitRefusals(t *testing.T) {
	for limits, want := range map[string]string{
		"{swap: 1g}":                         "limits.swap: a container's swap is limited only together with its memory",
		"{memory: unlimited, swap: 0}":       "write limits.memory too",
		"{memory: 5m}":                       "limits.memory: a container takes at least 6m",
		"{cpus: 0.009}":                      "limits.cpus: a container takes at least 0.01",
		"{memory: 8388607t, swap: 8388607t}": "out of range",
	} {
		t.Run(limits, func(t *testing.T) {
			src := writeDockerExport(t)
			addLimits(t, src, limits)
			assertLimitsRefused(t, src, Options{}, want)
		})
	}
	m := bundle.Manifest{Container: &bundle.Container{Compose: "own.yaml"}, Limits: &limits.Limits{PIDs: &limits.Limit{Max: 5}}}
	if err := checkContainerLimits(m); err == nil || !strings.Contains(err.Error(), "its own compose file") {
		t.Errorf("own compose: %v", err)
	}
}

func TestComposeLimits(t *testing.T) {
	for text, want := range map[string]map[string]any{
		"{}":                    {},
		"{memory: 1g}":          {"mem_limit": 1 << 30, "memswap_limit": -1},
		"{memory: 1g, swap: 0}": {"mem_limit": 1 << 30, "memswap_limit": 1 << 30},
		"{memory: 1g, swap: 512m, cpus: 1.5, pids: 100}":                         {"mem_limit": 1 << 30, "memswap_limit": 3 << 29, "cpus": 1.5, "pids_limit": 100},
		"{memory: unlimited, swap: unlimited, cpus: unlimited, pids: unlimited}": {"pids_limit": -1},
	} {
		t.Run(text, func(t *testing.T) {
			src := writeDockerExport(t)
			addLimits(t, src, text)
			m, err := bundle.Read(src)
			if err != nil {
				t.Fatal(err)
			}
			m.Container.Check = []string{"example", "check"}
			for name, render := range map[string]func() ([]byte, error){
				"compose":       func() ([]byte, error) { return Compose(m) },
				"check compose": func() ([]byte, error) { return CheckCompose(m, "/srv/docker/app/.stage") },
			} {
				out, err := render()
				if err != nil {
					t.Fatal(err)
				}
				var doc struct{ Services map[string]map[string]any }
				if err := yaml.Unmarshal(out, &doc); err != nil || len(doc.Services) != 1 {
					t.Fatalf("%s: %v\n%s", name, err, out)
				}
				for _, svc := range doc.Services {
					got := map[string]any{}
					for _, key := range []string{"mem_limit", "memswap_limit", "cpus", "pids_limit"} {
						if value, set := svc[key]; set {
							got[key] = value
						}
					}
					if !reflect.DeepEqual(got, want) {
						t.Errorf("%s: %v, want %v", name, got, want)
					}
				}
			}
		})
	}
}

// ctl asks the machine before it changes anything, and takes no answer as no.
func TestCtl_ContainerLimitsPreflight(t *testing.T) {
	for _, tc := range []struct{ name, answers, want string }{
		{"enforced", "MemoryLimit) echo true ;; PidsLimit) echo true ;; CPUCfsQuota) echo true ;; NCPU) echo 2 ;;", ""},
		{"unsupported", "MemoryLimit) echo false ;;", "limits.memory: this machine's container runtime cannot enforce it"},
		{"no answer", "", "docker info MemoryLimit: no answer"},
		{"too few CPUs", "MemoryLimit) echo true ;; PidsLimit) echo true ;; CPUCfsQuota) echo true ;; NCPU) echo 1 ;;", "limits.cpus: this machine has only 1 CPUs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "app")
			b := buildChangesBundle(t, dir, "", "limits: {memory: 1g, cpus: 1.5, pids: 64}\n")
			bin := t.TempDir()
			writeGoldenInput(t, filepath.Join(bin, "docker"), []byte(`#!/bin/sh
case $1 in
network) echo '"Subnet": "172.29.0.0/24"' ;;
info) field=${3#*.}; case ${field%\}\}} in `+tc.answers+` *) exit 1 ;; esac ;;
esac
`), 0o755)
			env := []string{"COMPOSE=" + fakeCompose(t, filepath.Dir(dir)), "PATH=" + bin + ":" + os.Getenv("PATH")}
			for _, verb := range []string{"install", "up"} {
				out, err := ctlRun(t, b, env, verb, "--accept-external-storage")
				if tc.want == "" {
					if err != nil {
						t.Fatalf("%s: %v\n%s", verb, err, out)
					}
					continue
				}
				if err == nil || !strings.Contains(out, tc.want) {
					t.Errorf("%s: %v\n%s", verb, err, out)
				}
				if exists(dir) || exists(filepath.Join(filepath.Dir(dir), "calls")) {
					t.Errorf("%s changed something before refusing", verb)
				}
			}
		})
	}
}
