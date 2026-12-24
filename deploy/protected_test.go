package deploy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProtectedRegistrationSurvivesGC(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "example")
	writeGoldenInput(t, file, []byte("installed"), 0755)
	if err := os.Mkdir(filepath.Join(dir, ".example"+recordSuffix), 0700); err != nil {
		t.Fatal(err)
	}
	l := Leftover{Kind: "shim", Path: file}
	if err := l.Remove(); err == nil || readString(t, file) != "installed" {
		t.Fatalf("removed protected registration: %v", err)
	}
}

func TestBuildReportsProposedHostChanges(t *testing.T) {
	opt := Options{Platform: "linux/amd64"}
	src := defined(t, goldenSrc(t, goldenCase{service: "example-apt", platform: "linux/amd64"}), goldenDefs(t))
	results, err := BuildAll([]BuildTarget{{src, t.TempDir()}}, opt)
	if err != nil {
		t.Fatal(err)
	}
	plan := strings.Join(results[0].Plan, "\n")
	for _, want := range []string{"/etc/systemd/system/rhumb.node-1.example-apt-01.service", "example-apt-pkg 1.0", "example-rpm 1.0-1", "Required on host: curl"} {
		if !strings.Contains(plan, want) {
			t.Errorf("missing %q in %q", want, plan)
		}
	}
}

func TestGuardChecksBackupBeforeRestoringShim(t *testing.T) {
	home, dir, defs := t.TempDir(), t.TempDir(), t.TempDir()
	home, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, filepath.Join(defs, "example-client.yaml"), []byte("binary: {name: app, path: /opt/example/app}\ncommand: [app]\nexpose: [app]\n"), 0600)
	if err := Build(defined(t, writeExport(t), defs), dir, Options{Platform: "darwin/arm64"}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(home, ".local/bin/app")
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, file, []byte("original"), 0700)
	out, err := ctlRun(t, dir, []string{"HOME=" + home}, "link")
	if err == nil || !strings.Contains(out, "--yes") || readString(t, file) != "original" {
		t.Fatalf("unexpected noninteractive link: %v %s", err, out)
	}
	run := ctlIn(t, dir, home)
	run("link", true)
	installed := readString(t, file)
	backup := filepath.Join(filepath.Dir(file), ".app"+recordSuffix, "original")
	if readString(t, backup) != "original" {
		t.Fatal("original lost")
	}
	writeGoldenInput(t, backup, []byte("changed"), 0700)
	run("unlink", false)
	if readString(t, file) != installed {
		t.Fatal("restored a changed backup")
	}
}
