package deploy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// runtimeShell is the runtime block of a container ctl, with docker and
// compose answering as given.
func runtimeShell(t *testing.T, docker string) (string, []string) {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "b")
	if err := Build(writeDockerExport(t), dst, Options{}); err != nil {
		t.Fatal(err)
	}
	_, block, ok := strings.Cut(readString(t, filepath.Join(dst, "ctl")), "\nRUNTIME=docker\n")
	block, _, end := strings.Cut(block, "\nimage_exists()")
	if !ok || !end {
		t.Fatal("no runtime block")
	}
	bin := t.TempDir()
	writeGoldenInput(t, filepath.Join(bin, "docker"), []byte("#!/bin/sh\n"+docker), 0o755)
	return "set -eu\nRUNTIME=docker\n" + block + "\n", []string{"PATH=" + bin + ":" + os.Getenv("PATH"), "COMPOSE=docker compose"}
}

func runShell(t *testing.T, script string, env []string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	writeGoldenInput(t, filepath.Join(dir, "ctl"), []byte(script), 0o755)
	return ctlRun(t, dir, env)
}

func TestContainerOnANetworkNeedsRecentDocker(t *testing.T) {
	script, env := runtimeShell(t, `case "$1" in version) echo "$DOCKER_HAS" ;; compose) echo "$COMPOSE_HAS" ;; esac`)
	for _, tc := range []struct{ docker, compose, want string }{
		{"28.0.0", "2.33.1", ""},
		{"29.10.2", "v5.8.1", ""},
		{"28.0.1+dfsg1", "2.40.0-desktop.1", ""},
		{"27.5.1", "2.33.1", "needs Docker 28.0.0 or later, and this machine has 27.5.1"},
		{"28.0.0", "2.33.0", "needs Docker Compose 2.33.1 or later, and this machine has 2.33.0"},
		{"28.0.0", "2.9.9", "needs Docker Compose 2.33.1"},
		{"", "2.33.1", "this machine has none that answers"},
	} {
		out, err := runShell(t, script+"runtime_preflight", append(env, "DOCKER_HAS="+tc.docker, "COMPOSE_HAS="+tc.compose))
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(out, tc.want)) {
			t.Errorf("%s with %s: %v, %q", tc.docker, tc.compose, err, out)
		}
	}
}

// A subnet is compared whole, not found inside another.
func TestNetworkFitsItsSubnet(t *testing.T) {
	script, env := runtimeShell(t, `printf '%s\n' 2001:db8::/64 172.29.0.0/24`)
	for subnet, want := range map[string]string{"172.29.0.0/24": "fits\n", "2001:db8::/64": "fits\n", "72.29.0.0/24": "no\n", "172.29.0.0/2": "no\n", "172.29.0.0/16": "no\n"} {
		if out, err := runShell(t, script+"if network_fits apps "+shQuote(subnet)+"; then echo fits; else echo no; fi", env); err != nil || out != want {
			t.Errorf("%s: %v, %q", subnet, err, out)
		}
	}
}

// Every step of a container's ctl that starts it asks for the versions, and
// for the device its network needs, before it changes anything.
func TestContainerCtlChecksTheMachineFirst(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "app")
	b := buildChangesBundle(t, dir, "", `memberships:
  - {network: home, subnet: 10.0.0.0/24, gateway: 10.0.0.254, parent: example0, ip: 10.0.0.21, mac: "02:00:00:00:00:21"}
`)
	bin := t.TempDir()
	calls := filepath.Join(bin, "calls")
	writeGoldenInput(t, filepath.Join(bin, "docker"), []byte(`#!/bin/sh
case "$1 $2" in
version*) echo "$DOCKER_HAS" ;;
"compose version") echo 2.40.0 ;;
"network inspect") exit 1 ;;
"image inspect" | "container ls" | "compose --project-directory") ;;
*) echo "$*" >>'`+calls+`' ;;
esac
`), 0o755)
	env := []string{"PATH=" + bin + ":" + os.Getenv("PATH")}
	for _, verb := range []string{"install", "up"} {
		out, err := ctlRun(t, b, append(env, "DOCKER_HAS=27.5.1"), verb, "--yes")
		if err == nil || !strings.Contains(out, "needs Docker 28.0.0 or later") || exists(dir) || exists(calls) {
			t.Errorf("%s with an old Docker: %v\n%s", verb, err, out)
		}
	}
	out, err := ctlRun(t, b, append(env, "DOCKER_HAS=28.0.0"), "install", "--yes")
	if err == nil || !strings.Contains(out, "no network device example0") || exists(calls) {
		t.Errorf("without the device: %v\n%s", err, out)
	}
}
