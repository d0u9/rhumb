package deploy

import (
	"cmp"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/d0u9/rhumb/internal/hostprogram"
)

func TestSystemPackageDeclarations(t *testing.T) {
	for _, decl := range []string{
		"binary: {name: app, apt: old}",
		"binary: {name: app, package: unknown}",
		"binary: {name: app, path: /app}\npackages: {one: {apt: {name: bad}}}",
		"binary: {name: app, path: /app}\npackages: {one: {dnf: {name: --bad, version: '1'}}}",
		"binary: {name: app, path: /app}\npackages: {one: {rpm: {name: bad, version: '1'}}}",
	} {
		var s hostprogram.Service
		dec := yaml.NewDecoder(strings.NewReader(decl + "\ncommand: [app]\n"))
		dec.KnownFields(true)
		if err := cmp.Or(dec.Decode(&s), s.Check()); err == nil {
			t.Errorf("accepted %s", decl)
		}
	}
}

// --yes approves without reading an answer, passes the approval on to the
// package manager, and still stops when the plan changed.
func TestSystemPackagesApprovedByOption(t *testing.T) {
	for _, m := range packageManagers {
		for state, want := range map[string]string{"accepted": "installed: 1.2", "changed": "Package plan changed", "unsafe": "install-only"} {
			t.Run(m.name+"/"+state, func(t *testing.T) {
				bin := fakePackageTools(t, m.name)
				svc := hostprogram.Service{Program: hostprogram.Program{Packages: map[string]hostprogram.SystemPackage{"dep": {m.name: {Name: "example", Version: "1.2"}}}}}
				cmd := exec.Command("sh", "-ec", "YES=--yes\n"+askShell+packageScript(svc, pathSource{})+"\ninstall_packages")
				cmd.Env = []string{"PATH=" + bin, "STATE=" + state, "LOG=" + filepath.Join(bin, "changes")}
				out, err := cmd.CombinedOutput()
				if (err == nil) != (state == "accepted") || !strings.Contains(string(out), want) || strings.Contains(string(out), "[y/N]") {
					t.Fatalf("%v: %s", err, out)
				}
				if state != "accepted" {
					if exists(filepath.Join(bin, "changes")) {
						t.Fatal("ran a transaction that was not the approved one")
					}
					return
				}
				if got := readString(t, filepath.Join(bin, "changes")); !strings.HasPrefix(got, "-y ") {
					t.Fatalf("package manager would ask again: %q", got)
				}
			})
		}
	}
}

// fakePackageTools is a PATH holding only one fake package manager.
func fakePackageTools(t *testing.T, manager string) string {
	t.Helper()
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
		if m.name == manager {
			writeGoldenInput(t, filepath.Join(bin, m.query), []byte(fakePackageQuery), 0755)
			writeGoldenInput(t, filepath.Join(bin, m.install), []byte(fakePackageTransaction), 0755)
		}
	}
	return bin
}

func TestSystemPackageSafety(t *testing.T) {
	for _, tc := range []struct {
		manager, state, want string
		success              bool
	}{
		{"apt", "exact", "installed: 1.2", true}, {"dnf", "exact", "installed: 1.2", true},
		{"apt", "older", "Refusing to change", false}, {"dnf", "older", "Refusing to change", false},
		{"apt", "missing", "approve package installation with --yes", false}, {"dnf", "missing", "approve package installation with --yes", false},
		{"apt", "unsafe", "install-only", false}, {"dnf", "unsafe", "install-only", false},
		{"apt", "accepted", "installed: 1.2", true}, {"dnf", "accepted", "installed: 1.2", true},
		{"apt", "changed", "Package plan changed", false}, {"dnf", "changed", "Package plan changed", false},
		{"apt", "wrong", "installed: 1.3", false}, {"dnf", "wrong", "installed: 1.3", false},
		{"apt", "absent", "still missing", false}, {"dnf", "absent", "still missing", false},
	} {
		t.Run(tc.manager+"/"+tc.state, func(t *testing.T) {
			bin := fakePackageTools(t, tc.manager)
			svc := hostprogram.Service{Program: hostprogram.Program{Packages: map[string]hostprogram.SystemPackage{"dep": {tc.manager: {Name: "example", Version: "1.2"}}}}}
			script := "YES=\n" + askShell + packageScript(svc, pathSource{}) + "\ninstall_packages"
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
    [ "$1" != -y ] || shift
    case "$*" in
     "--no-upgrade --no-remove --no-install-recommends install example=1.2"|"--cacheonly --setopt=install_weak_deps=False install example-1.2") exit 0 ;;
     *) exit 1 ;;
    esac ;;
esac
`
