package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSystemPackageDeclarations(t *testing.T) {
	for _, decl := range []string{
		"binary: {name: app, apt: old}",
		"binary: {name: app, package: unknown}",
		"binary: {name: app, path: /app}\npackages: {one: {apt: {name: bad}}}",
		"binary: {name: app, path: /app}\npackages: {one: {dnf: {name: --bad, version: '1'}}}",
		"binary: {name: app, path: /app}\npackages: {one: {rpm: {name: bad, version: '1'}}}",
	} {
		dir := t.TempDir()
		writeGoldenInput(t, filepath.Join(dir, "app.yaml"), []byte(decl+"\ncommand: [app]\n"), 0600)
		if _, err := LoadService("app", dir); err == nil {
			t.Errorf("accepted %s", decl)
		}
	}
}

func TestSystemPackageSafety(t *testing.T) {
	for _, tc := range []struct {
		manager, state, want string
		success              bool
	}{
		{"apt", "exact", "installed: 1.2", true}, {"dnf", "exact", "installed: 1.2", true},
		{"apt", "older", "Refusing to change", false}, {"dnf", "older", "Refusing to change", false},
		{"apt", "missing", "interactive terminal", false}, {"dnf", "missing", "interactive terminal", false},
		{"apt", "unsafe", "install-only", false}, {"dnf", "unsafe", "install-only", false},
		{"apt", "accepted", "installed: 1.2", true}, {"dnf", "accepted", "installed: 1.2", true},
		{"apt", "changed", "Package plan changed", false}, {"dnf", "changed", "Package plan changed", false},
		{"apt", "wrong", "installed: 1.3", false}, {"dnf", "wrong", "installed: 1.3", false},
		{"apt", "absent", "still missing", false}, {"dnf", "absent", "still missing", false},
	} {
		t.Run(tc.manager+"/"+tc.state, func(t *testing.T) {
			bin := t.TempDir()
			for _, name := range []string{"grep", "sed"} {
				path, err := exec.LookPath(name)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(path, filepath.Join(bin, name)); err != nil {
					t.Fatal(err)
				}
			}
			for _, m := range packageManagers {
				if m.name != tc.manager {
					continue
				}
				writeGoldenInput(t, filepath.Join(bin, m.query), []byte(fakePackageQuery), 0755)
				writeGoldenInput(t, filepath.Join(bin, m.install), []byte(fakePackageTransaction), 0755)
			}
			svc := Service{Packages: map[string]SystemPackage{"dep": {tc.manager: {Name: "example", Version: "1.2"}}}}
			script := packageScript(svc, pathSource{}) + "\ninstall_packages"
			installed := tc.state == "accepted" || tc.state == "wrong" || tc.state == "absent"
			if installed || tc.state == "changed" {
				// Simulate a terminal only inside this isolated fake-manager script.
				script = strings.Replace(script, "[ -t 0 ]", "true", 1)
			}
			cmd := exec.Command("sh", "-ec", script)
			cmd.Env = []string{"PATH=" + bin, "STATE=" + tc.state, "LOG=" + filepath.Join(bin, "changes")}
			cmd.Stdin = strings.NewReader("y\n")
			out, err := cmd.CombinedOutput()
			if (err == nil) != tc.success || !strings.Contains(string(out), tc.want) || exists(filepath.Join(bin, "changes")) != installed {
				t.Fatalf("%v: %s", err, out)
			}
		})
	}
}

const fakePackageQuery = `#!/bin/sh
if [ -f "$LOG" ]; then
 case "$STATE" in accepted) STATE=exact ;; wrong) STATE=other ;; esac
fi
case "$STATE" in other) version=1.3 ;; exact) version=1.2 ;; older) version=1.0 ;; *) exit 1 ;; esac
case "$0" in */rpm) echo "$version" ;; *) echo "install ok installed $version" ;; esac
`
const fakePackageTransaction = `#!/bin/sh
version=1.2
if [ "$STATE" = changed ]; then
 if [ -f "$LOG.plan" ]; then version=1.3; else : > "$LOG.plan"; fi
fi
case "$1" in
 -s)
  echo "Inst example ($version example)"
  if [ "$STATE" = unsafe ]; then echo "1 upgraded, 1 newly installed, 0 to remove and 4 not upgraded."
  else echo "0 upgraded, 1 newly installed, 0 to remove and 4 not upgraded."; fi ;;
 --assumeno)
  echo 'Installing:'
  echo " example x86_64 $version example 1 M"
  echo 'Transaction Summary'
  echo 'Install 1 Package'
  if [ "$STATE" = unsafe ]; then echo 'Upgrading:'; fi
  echo 'Operation aborted.'
  exit 1 ;;
 *) echo "$*" >> "$LOG"
    case "$*" in
     "--no-upgrade --no-remove --no-install-recommends install example=1.2"|"--cacheonly --setopt=install_weak_deps=False install example-1.2") exit 0 ;;
     *) exit 1 ;;
    esac ;;
esac
`
