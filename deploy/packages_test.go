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
		"binary: {name: app, path: /app}\npackages: {one: {apt: {name: --bad}}}",
		"binary: {name: app, path: /app}\npackages: {one: {dnf: {name: --bad, version: '1'}}}",
		"binary: {name: app, path: /app}\npackages: {one: {apt: {}}}",
		"binary: {name: app, path: /app}\npackages: {one: {apt: {name: a, version: }}}",
		"binary: {name: app, path: /app}\npackages: {one: {apt: {name: a, versoin: '1'}}}",
		"binary: {name: app, path: /app}\npackages: {one: {apt: {Debian: {name: a}}}}",
		"binary: {name: app, path: /app}\npackages: {one: {apt: {debian: a}}}",
		"binary: {name: app, path: /app}\npackages: {one: {apt: {debian: {name: a}}}, two: {apt: {debian: {name: a}}}}",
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
				svc := hostprogram.Service{Program: hostprogram.Program{Packages: map[string]hostprogram.SystemPackage{"dep": {m.name: {"": {Name: "example", Version: "1.2"}}}}}}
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
	for _, name := range []string{"awk", "grep", "sed"} {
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
			svc := hostprogram.Service{Program: hostprogram.Program{Packages: map[string]hostprogram.SystemPackage{"dep": {tc.manager: {"": {Name: "example", Version: "1.2"}}}}}}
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
  echo 'Package Arch Version Repository Size'
  echo 'Installing:'
  echo " example x86_64 $version example 1 M"
  if [ "$STATE" = unsafe ]; then echo 'Upgrading:'; fi
  echo
  echo 'Transaction Summary:'
  echo ' Installing: 1 package'
  echo
  echo 'After this operation, 1 MiB extra will be used (install 1 MiB, remove 0 B).'
  echo 'Operation aborted by the user.'
  exit 1 ;;
 *) echo "$*" >> "$LOG"
    [ "$1" != -y ] || shift
    case "$*" in
     "--no-upgrade --no-remove --no-install-recommends install example=1.2"|"--setopt=*.metadata_expire=never --setopt=install_weak_deps=False install example-1.2") exit 0 ;;
     *) exit 1 ;;
    esac ;;
esac
`

// dnf's own words, of its versions 4 and 5: an install is told from anything that
// changes what is installed.
func TestDnfPlan(t *testing.T) {
	const five = "Updating and loading repositories:\nRepositories loaded.\nPackage         Arch   Version         Repository      Size\nInstalling:\n cowsay         noarch 0:3.8.4-5.fc44  fedora      80.5 KiB\nInstalling dependencies:\n perl-File-Find noarch 0:1.44-525.fc44 updates     42.0 KiB\n\nTransaction Summary:\n Installing:         2 packages\n\nTotal size of inbound packages is 218 KiB. Need to download 218 KiB.\nAfter this operation, 791 KiB extra will be used (install 791 KiB, remove 0 B).\nOperation aborted by the user.\n"
	const line = "================================\n"
	const four = "Last metadata expiration check: 0:00:01 ago.\nDependencies resolved.\n" + line + " Package      Architecture  Version    Repository  Size\n" + line + "Installing:\n figlet       x86_64        2.2.5-39   appstream   139 k\n\nTransaction Summary\n" + line + "Install  1 Package\n\nTotal download size: 139 k\nInstalled size: 669 k\nOperation aborted.\n"
	for _, tc := range []struct {
		name, output, status string
		accepted             bool
		want                 string
	}{
		{"version 5", five, "1", true, " cowsay "},
		{"version 4", four, "1", true, " figlet "},
		{"it ran", five, "0", false, ""},
		{"an upgrade beside it", strings.Replace(five, "Installing dependencies:", "Upgrading:", 1), "1", false, ""},
		{"a removal beside it", strings.Replace(five, " Installing:         2 packages", " Installing:         2 packages\n Removing:           1 package", 1), "1", false, ""},
		{"an upgrade of version 4", strings.Replace(four, "Install  1 Package", "Install  1 Package\nUpgrade  1 Package", 1), "1", false, ""},
		{"a replaced package", strings.Replace(five, "Installing dependencies:", "   replacing cow noarch 0:1 fedora 1 KiB\nInstalling dependencies:", 1), "1", false, ""},
		{"a heading nobody knows", strings.Replace(five, "Installing dependencies:", "Skipping packages with conflicts:", 1), "1", false, ""},
		{"no summary", strings.Replace(five, " Installing:         2 packages\n", "", 1), "1", false, ""},
		{"no such package", "Failed to resolve the transaction:\nNo match for argument: figlet\n", "1", false, "No match"},
		{"no lists", "Error: Cache-only enabled but no cache for 'fedora'\n", "1", false, "run dnf makecache"},
	} {
		dir := t.TempDir()
		writeGoldenInput(t, filepath.Join(dir, "output"), []byte(tc.output), 0o600)
		script := "set -eu\ndnf() { cat " + shQuote(filepath.Join(dir, "output")) + "; return " + tc.status + "; }\n" + dnfManager.functions + "\npackage_plan install figlet\n"
		out, err := runShell(t, script, nil)
		if (err == nil) != tc.accepted || !strings.Contains(out, tc.want) || tc.accepted && strings.Contains(out, "remove") {
			t.Errorf("%s: %v\n%s", tc.name, err, out)
		}
	}
}

// A package may be named for a distribution, for one release of it, or for whatever
// has its manager.
func TestPackagesByDistribution(t *testing.T) {
	pins := hostprogram.PackagePins{"debian-12": {Name: "libold"}, "debian": {Name: "libnew"}, "ubuntu": {Name: "libother", Version: "1.2"}}
	for _, tc := range []struct {
		name, release, want string
		pins                hostprogram.PackagePins
	}{
		{"a release", "ID=debian\nVERSION_ID=\"12\"\n", "System package dep: libold as offered (installed: 1.2)", pins},
		{"another release", "ID=debian\nVERSION_ID=13\n", "libnew as offered", pins},
		{"another distribution", "ID=ubuntu\nVERSION_ID=24.04\nID_LIKE=debian\n", "libother 1.2", pins},
		{"one it does not name", "ID=mint\nVERSION_ID=22\nID_LIKE=\"ubuntu debian\"\n", "No apt package is declared for dep on mint 22. Nothing was changed.", pins},
		{"any", "", "libany as offered", hostprogram.PackagePins{"": {Name: "libany"}}},
	} {
		bin := fakePackageTools(t, "apt")
		file := filepath.Join(bin, "os-release")
		if tc.release != "" {
			writeGoldenInput(t, file, []byte(tc.release), 0o600)
		}
		svc := hostprogram.Service{Program: hostprogram.Program{Packages: map[string]hostprogram.SystemPackage{"dep": {"apt": tc.pins}}}}
		script := "YES=\n" + askShell + strings.ReplaceAll(packageScript(svc, pathSource{}), osReleaseFiles, file) + "\ninstall_packages"
		cmd := exec.Command("sh", "-ec", script)
		cmd.Env = []string{"PATH=" + bin, "STATE=exact", "LOG=" + filepath.Join(bin, "changes")}
		out, err := cmd.CombinedOutput()
		if (err != nil) != strings.HasPrefix(tc.want, "No apt") || !strings.Contains(string(out), tc.want) {
			t.Errorf("%s: %v\n%s", tc.name, err, out)
		}
	}
}

// A name that another package only provides is told from the plan, before it is
// installed and still missing.
func TestPackageProvidedByAnother(t *testing.T) {
	for _, m := range packageManagers {
		bin := fakePackageTools(t, m.name)
		svc := hostprogram.Service{Program: hostprogram.Program{Packages: map[string]hostprogram.SystemPackage{"dep": {m.name: {"": {Name: "other", Version: "1.2"}}}}}}
		cmd := exec.Command("sh", "-ec", "YES=--yes\n"+askShell+packageScript(svc, pathSource{})+"\ninstall_packages")
		cmd.Env = []string{"PATH=" + bin, "STATE=accepted", "LOG=" + filepath.Join(bin, "changes")}
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "No package is called other here") || exists(filepath.Join(bin, "changes")) {
			t.Errorf("%s: %v\n%s", m.name, err, out)
		}
	}
}

// With two managers on a machine, its distribution's own is used.
func TestPackagesOfTheDistributionsManager(t *testing.T) {
	svc := hostprogram.Service{Program: hostprogram.Program{Packages: map[string]hostprogram.SystemPackage{"dep": {"apt": {"": {Name: "deb"}}, "dnf": {"": {Name: "rpm"}}}}}}
	for release, want := range map[string]string{
		"ID=debian\n": "dep: deb ", "ID=fedora\n": "dep: rpm ", "ID=rocky\nID_LIKE='rhel centos fedora'\n": "dep: rpm ", "ID=example\n": "Cannot identify a unique",
	} {
		bin, other := fakePackageTools(t, "apt"), fakePackageTools(t, "dnf")
		file := filepath.Join(bin, "os-release")
		writeGoldenInput(t, file, []byte(release), 0o600)
		script := "YES=\n" + askShell + strings.ReplaceAll(packageScript(svc, pathSource{}), osReleaseFiles, file) + "\ninstall_packages"
		cmd := exec.Command("sh", "-ec", script)
		cmd.Env = []string{"PATH=" + bin + ":" + other, "STATE=exact", "LOG=" + filepath.Join(bin, "changes")}
		out, err := cmd.CombinedOutput()
		if (err != nil) != strings.HasPrefix(want, "Cannot") || !strings.Contains(string(out), want) {
			t.Errorf("%q: %v\n%s", release, err, out)
		}
	}
}
