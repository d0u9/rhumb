package deploy

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/limits"
	"gopkg.in/yaml.v3"
)

// limitedExport is a host export whose manifest carries limits.
func limitedExport(t *testing.T, c goldenCase, limits string) string {
	t.Helper()
	src := defined(t, goldenSrc(t, c), goldenDefs(t))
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
	opt := goldenOptions(c)
	assertLimitsRefused(t, limitedExport(t, c, "{memory: 1g, swap: 0, cpus: unlimited}"), opt, "limits memory, swap: launchd cannot limit a program")
	dst := filepath.Join(t.TempDir(), "bundle")
	if err := Build(limitedExport(t, c, "{memory: unlimited, pids: unlimited, open_files: 4096}"), dst, opt); err != nil {
		t.Fatalf("unlimited needs nothing enforced: %v", err)
	}
	ctl := readString(t, filepath.Join(dst, "ctl"))
	for _, key := range []string{"Soft", "Hard"} {
		if !strings.Contains(ctl, "<key>"+key+"ResourceLimits</key><dict><key>NumberOfFiles</key><integer>4096</integer></dict>") {
			t.Errorf("the plist has no %s limit", key)
		}
	}
}

func TestContainerLimitRefusals(t *testing.T) {
	for limits, want := range map[string]string{
		"{swap: 1g}":                         "limits.swap: a container's swap is limited only together with its memory",
		"{memory: unlimited, swap: 0}":       "write limits.memory too",
		"{memory: 5m}":                       "limits.memory: a container takes at least 6m",
		"{pids: 4194305}":                    "limits.pids: Linux has at most 4194304 processes",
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
		"{memory: unlimited, swap: unlimited, cpus: unlimited, pids: unlimited}": {"pids_limit": 4194304},
		"{open_files: 4096}": {"ulimits": map[string]any{"nofile": 4096}},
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
					for _, key := range []string{"mem_limit", "memswap_limit", "cpus", "pids_limit", "ulimits"} {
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
		{"unsupported", "CPUCfsQuota) echo true ;; NCPU) echo 2 ;; MemoryLimit) echo false ;;", "limits.memory: this machine's container runtime cannot enforce it"},
		{"no answer", "", "docker info CPUCfsQuota: no answer"},
		{"too few CPUs", "MemoryLimit) echo true ;; PidsLimit) echo true ;; CPUCfsQuota) echo true ;; NCPU) echo 1 ;;", "limits.cpus: this machine's container runtime has fewer CPUs: 1"},
		{"no CPU count", "MemoryLimit) echo true ;; PidsLimit) echo true ;; CPUCfsQuota) echo true ;;", "does not say how many CPUs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "app")
			b := buildChangesBundle(t, dir, "", "limits: {memory: 1g, cpus: 1.5, pids: 64}\n")
			bin := t.TempDir()
			writeGoldenInput(t, filepath.Join(bin, "docker"), []byte(dockerRuns+`case $1 in
network) echo '"Subnet": "172.29.0.0/24"' ;;
info) case $3 in *SecurityOptions*) exit ;; esac; field=${3#*.}; case ${field%\}\}} in `+tc.answers+` *) exit 1 ;; esac ;;
esac
`), 0o755)
			env := []string{"COMPOSE=" + fakeCompose(t, filepath.Dir(dir)), "PATH=" + bin + ":" + os.Getenv("PATH")}
			for _, verb := range []string{"install", "start"} {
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

// limitedCtl is the ctl of a systemd bundle with limits, reading its cgroups
// from cgroups instead of the machine's.
func limitedCtl(t *testing.T, service, limits, cgroups string) string {
	t.Helper()
	c := goldenCase{service: service, platform: "linux/amd64"}
	dst := filepath.Join(t.TempDir(), "bundle")
	if err := Build(limitedExport(t, c, limits), dst, goldenOptions(c)); err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(readString(t, filepath.Join(dst, "ctl")), cgroupFS, cgroups)
}

func TestSystemdLimitSettings(t *testing.T) {
	c := goldenCase{service: "example-path", platform: "linux/amd64"}
	assertLimitsRefused(t, limitedExport(t, c, "{cpus: 0.125}"), goldenOptions(c), "limits.cpus: systemd takes whole percents")
	assertLimitsRefused(t, limitedExport(t, c, "{pids: 4194305}"), goldenOptions(c), "limits.pids: Linux has at most 4194304 processes")

	settings := []string{"MemoryMax=", "MemorySwapMax=", "CPUQuota=", "TasksMax="}
	for limits, want := range map[string][]string{
		"{}":                                 nil,
		"{swap: 0}":                          {"MemorySwapMax=0"},
		"{memory: 1g, cpus: 1.5, pids: 100}": {"MemoryMax=1073741824", "CPUQuota=150%", "TasksMax=100"},
		"{memory: unlimited, swap: unlimited, cpus: unlimited, pids: unlimited}": {"MemoryMax=infinity", "MemorySwapMax=infinity", "TasksMax=infinity"},
	} {
		for _, service := range []string{"example-path", "example-schedule"} {
			ctl := limitedCtl(t, service, limits, cgroupFS)
			var got []string
			for line := range strings.Lines(ctl) {
				line = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(line), `echo "`), `"`)
				if slices.ContainsFunc(settings, func(s string) bool { return strings.HasPrefix(line, s) }) {
					got = append(got, line)
				}
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s %s: %q, want %q", service, limits, got, want)
			}
			if finite := slices.ContainsFunc(want, func(s string) bool { return !strings.HasSuffix(s, "=infinity") }); strings.Contains(ctl, "require_limit ") != finite {
				t.Errorf("%s %s: wrong check of the machine", service, limits)
			}
		}
	}
}

func TestCtl_SystemdLimitsPreflight(t *testing.T) {
	const all = "MemoryMax MemorySwapMax CPUQuotaPerSecUSec TasksMax"
	for _, tc := range []struct {
		name, controllers, properties string
		swap                          bool
		want                          string
	}{
		{"enforced", "cpuset cpu io memory pids", all, true, ""},
		{"no unified hierarchy", "", all, true, "limits.memory: this machine cannot enforce it"},
		{"no controller", "cpuset memory pids", all, true, "limits.cpus: this machine cannot enforce it, or does not say so: no cpu controller"},
		{"old systemd", "cpu memory pids", "MemoryMax", true, "its systemd has no MemorySwapMax"},
		{"no swap accounting", "cpu memory pids", all, false, "its kernel does not account for swap"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cgroups := t.TempDir()
			if tc.controllers != "" {
				writeGoldenInput(t, filepath.Join(cgroups, "cgroup.controllers"), []byte(tc.controllers+"\n"), 0o600)
			}
			if tc.swap {
				if err := os.Mkdir(filepath.Join(cgroups, "system.slice"), 0o700); err != nil {
					t.Fatal(err)
				}
				writeGoldenInput(t, filepath.Join(cgroups, "system.slice", "memory.swap.max"), nil, 0o600)
			}
			ctl := limitedCtl(t, "example-path", "{memory: 1g, swap: 0, cpus: 1, pids: 9}", cgroups)
			_, body, ok := strings.Cut(ctl, "\nrefuse_limit() {")
			body, _, ends := strings.Cut(body, "\nplan_systemd() {")
			if !ok || !ends {
				t.Fatal("ctl has no check of the machine")
			}
			script := "set -eu\nsystemctl() { for p in " + tc.properties + "; do [ \"$p\" != \"$3\" ] || echo \"$p=x\"; done; }\nrefuse_limit() {" + body + "\nlimits_preflight\n"
			out, err := exec.Command("sh", "-c", script).CombinedOutput()
			if (err == nil) != (tc.want == "") || !strings.Contains(string(out), tc.want) {
				t.Errorf("%v: %s; want %q", err, out, tc.want)
			}
		})
	}
}

// A machine that cannot enforce a limit is left as it was.
func TestCtl_SystemdLimitsRefusedBeforeChanges(t *testing.T) {
	for _, service := range []string{"example-path", "example-schedule"} {
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		run := systemdHarnessOf(t, root, limitedCtl(t, service, "{memory: 1g}", filepath.Join(root, "no-cgroups")))
		for _, verb := range []string{"install"} {
			if calls, err := run(verb); err == nil || calls != "as_root\n" {
				t.Errorf("%s %s: %v, calls %q", service, verb, err, calls)
			}
		}
	}
}

// Every ctl asks for the machine's highest number of open files, and refuses more
// before it changes anything.
func TestOpenFilesPreflight(t *testing.T) {
	most := filepath.Join(t.TempDir(), "nr_open")
	writeGoldenInput(t, most, []byte("5000\n"), 0o600)
	bin := t.TempDir()
	writeGoldenInput(t, filepath.Join(bin, "sysctl"), []byte("#!/bin/sh\necho 5000\n"), 0o755)
	for _, tc := range []struct{ platform, check string }{{"linux/amd64", "limits_preflight"}, {"darwin/arm64", "check_open_files"}} {
		for asked, want := range map[string]string{"5000": "", "5001": "gives a process at most 5000"} {
			c := goldenCase{service: "example-path", platform: tc.platform}
			dst := filepath.Join(t.TempDir(), "bundle")
			if err := Build(limitedExport(t, c, "{open_files: "+asked+"}"), dst, goldenOptions(c)); err != nil {
				t.Fatal(err)
			}
			ctl := strings.ReplaceAll(readString(t, filepath.Join(dst, "ctl")), "/proc/sys/fs/nr_open", most)
			if !regexp.MustCompile(`(?m)^(install\)|\t).*` + tc.check + `;`).MatchString(ctl) {
				t.Errorf("%s: install does not ask", tc.platform)
			}
			shell := "set -eu\n"
			for _, name := range []string{"check_open_files", "limits_preflight"} {
				shell += regexp.MustCompile(`(?ms)^` + name + `\(\) \{.*?^\}\n`).FindString(ctl)
			}
			cmd := exec.Command("sh", "-c", shell+tc.check)
			cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
			out, err := cmd.CombinedOutput()
			if (err == nil) != (want == "") || !strings.Contains(string(out), want) {
				t.Errorf("%s asks for %s: %v\n%s", tc.platform, asked, err, out)
			}
		}
	}
}
