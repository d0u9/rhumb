package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/deploy"
)

func TestDeployGC_SaysWhereItLooked(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	run := func(args ...string) string {
		var out strings.Builder
		if err := Execute(append([]string{"deploy", "gc", "--label-prefix", "example-none"}, args...), strings.NewReader(""), &out, &out, Settings{}); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	bin := filepath.Join(home, ".local", "bin")
	got := run()
	if !strings.HasPrefix(got, "nothing left behind in ") || !strings.Contains(got, bin) || !strings.Contains(got, "/etc/systemd/system") {
		t.Errorf("got %q", got)
	}
	shim := filepath.Join(bin, "example")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shim, []byte("#!/bin/sh\n# rhumb-bundle: "+filepath.Join(home, "gone")+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := run(); !strings.Contains(got, shim) || !strings.Contains(got, "run again with --yes") {
		t.Errorf("got %q", got)
	}
	run("--yes")
	if _, err := os.Stat(shim); !os.IsNotExist(err) {
		t.Errorf("the shim is still there: %v", err)
	}
}

// One leftover that cannot be read or removed stops none of the others, and the
// command still fails.
func TestDeployGC_GoesOnAfterAFailure(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	bin := filepath.Join(home, ".local", "bin")
	record := filepath.Join(bin, ".a.rhumb-managed")
	if err := os.MkdirAll(record, 0o755); err != nil {
		t.Fatal(err)
	}
	shim := []byte("#!/bin/sh\n# rhumb-bundle: " + filepath.Join(home, "gone") + "\n")
	for name, body := range map[string][]byte{"a": shim, "b": shim, ".a.rhumb-managed/owner": []byte("x:/another\n")} {
		if err := os.WriteFile(filepath.Join(bin, name), body, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var out strings.Builder
	err := Execute([]string{"deploy", "gc", "--yes", "--label-prefix", "example-none"}, strings.NewReader(""), &out, &out, Settings{})
	if err == nil || !strings.Contains(err.Error(), "registered to another bundle") {
		t.Errorf("got %v", err)
	}
	for name, kept := range map[string]bool{"a": true, "b": false} {
		if _, err := os.Stat(filepath.Join(bin, name)); (err == nil) != kept {
			t.Errorf("%s: %v\n%s", name, err, out.String())
		}
	}
}

// What gc leaves to root is printed with its script, and is no failure.
func TestPrintLeftovers_ByHand(t *testing.T) {
	var out strings.Builder
	left := []deploy.Leftover{{Kind: "example", Path: "/etc/example.service", Bundle: "/srv/gone", ByHand: "example-script"}}
	if err := removeLeftovers(&out, left, true); err != nil {
		t.Fatal(err)
	}
	want := "example /etc/example.service (bundle /srv/gone is gone)\ngc does not remove it; run this as root:\nexample-script\n"
	if out.String() != want {
		t.Errorf("got %q, want %q", out.String(), want)
	}
}

func TestDeployGC_FailsOnWhatItCannotRead(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads every file")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, mode := range map[string]os.FileMode{"a": 0o755, "b": 0} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n# rhumb-bundle: "+filepath.Join(home, "gone")+"\n"), mode); err != nil {
			t.Fatal(err)
		}
	}
	var out strings.Builder
	err := Execute([]string{"deploy", "gc", "--label-prefix", "example-none"}, strings.NewReader(""), &out, &out, Settings{})
	if err == nil || !strings.Contains(err.Error(), filepath.Join(bin, "b")) || !strings.Contains(out.String(), filepath.Join(bin, "a")) {
		t.Errorf("got %v\n%s", err, out.String())
	}
}

// A directory of commands is taken as a shell would have it, and none is searched that
// depends on where gc runs.
func TestDeployGC_Commands(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	run := func(dir string) (string, error) {
		var out strings.Builder
		err := Execute([]string{"deploy", "gc", "--label-prefix", "example-none", "--commands=" + dir}, strings.NewReader(""), &out, &out, Settings{})
		return out.String(), err
	}
	if out, err := run("~/bin"); err != nil || !strings.Contains(out, ", "+filepath.Join(home, "bin")+"\n") {
		t.Errorf("below the home: %v, %s", err, out)
	}
	if out, err := run("bin"); err == nil || !strings.Contains(err.Error(), `--commands "bin" is not an absolute path`) {
		t.Errorf("a relative one: %v, %s", err, out)
	}
}
