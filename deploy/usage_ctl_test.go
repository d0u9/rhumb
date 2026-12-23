package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCtl_ContainerStatusShowsUsage(t *testing.T) {
	for name, tc := range map[string]struct{ docker, want string }{
		"limited": {"/srv.app 3 1073741824 1610612736 1500000000 64",
			"srv.app: restarted 3 times; limits: memory 1G, swap 512M, cpus 1.5, pids 64\n"},
		"no swap": {"/srv.app 0 1073741824 1073741824 0 4194304",
			"srv.app: restarted 0 times; limits: memory 1G, swap 0B, cpus unlimited, pids unlimited\n"},
		"unlimited": {"/srv.app 0 0 0 0 unset",
			"srv.app: restarted 0 times; limits: memory unlimited, swap unlimited, cpus unlimited, pids not set\n"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "app")
			b := buildChangesBundle(t, dir, "", "")
			bin := t.TempDir()
			writeGoldenInput(t, filepath.Join(bin, "docker"), []byte("#!/bin/sh\ncase $1 in stats) echo usage of $5 ;; inspect) echo '"+tc.docker+"' ;; esac\n"), 0o755)
			env := []string{"COMPOSE=" + fakeCompose(t, filepath.Dir(dir)), "PATH=" + bin + ":" + os.Getenv("PATH")}
			// Without a container there is nothing to show.
			if out, err := ctlRun(t, b, env, "status"); err != nil || strings.Contains(out, "usage") {
				t.Fatalf("not running: %v\n%s", err, out)
			}
			writeGoldenInput(t, filepath.Join(filepath.Dir(dir), "container"), nil, 0o600)
			if out, err := ctlRun(t, b, env, "status"); err != nil || !strings.HasSuffix(out, "usage of id\n"+tc.want) {
				t.Errorf("%v\n%s; want %s", err, out, tc.want)
			}
		})
	}
}

func TestCtl_SystemdStatusShowsUsage(t *testing.T) {
	ctl := goldenBuild(t, goldenDefs(t), goldenCase{service: "example-path", platform: "linux/amd64"})
	_, body, ok := strings.Cut(ctl, "\nusage() {")
	body, _, ends := strings.Cut(body, "\nplan_systemd() {")
	if !ok || !ends {
		t.Fatal("ctl shows no usage")
	}
	for name, tc := range map[string]struct{ show, want string }{
		"limited": {"MemoryCurrent=1572864\nMemoryMax=1073741824\nMemorySwapCurrent=0\nMemorySwapMax=0\nCPUUsageNSec=2500000000\nCPUQuotaPerSecUSec=1.500000s\nTasksCurrent=4\nTasksMax=64\nNRestarts=2\nLoadState=loaded\n",
			"memory: 1.5M of 1G\nswap: 0B of 0B\ncpu: 2s used, at most 1.500000s a second\npids: 4 of 64\nrestarted 2 times\n"},
		"unlimited": {"MemoryCurrent=1024\nMemoryMax=infinity\nCPUUsageNSec=1\nCPUQuotaPerSecUSec=infinity\nTasksCurrent=1\nTasksMax=infinity\nNRestarts=0\nLoadState=loaded\n",
			"memory: 1K of unlimited\ncpu: 0s used, unlimited\npids: 1 of unlimited\nrestarted 0 times\n"},
		"stopped": {"MemoryCurrent=[not set]\nMemoryMax=1073741824\nCPUUsageNSec=18446744073709551615\nTasksCurrent=[not set]\nTasksMax=64\nNRestarts=0\nLoadState=loaded\n",
			"restarted 0 times\n"},
		"not installed": {"MemoryMax=infinity\nNRestarts=0\nLoadState=not-found\n", ""},
	} {
		t.Run(name, func(t *testing.T) {
			script := "set -eu\nLABEL=example\nsystemctl() { printf '%s' \"$SHOWN\"; }\nusage() {" + body + "\nusage\n"
			cmd := exec.Command("sh", "-c", script)
			cmd.Env = append(os.Environ(), "SHOWN="+tc.show)
			if out, err := cmd.CombinedOutput(); err != nil || string(out) != tc.want {
				t.Errorf("%v\n%s; want %s", err, out, tc.want)
			}
		})
	}
}
