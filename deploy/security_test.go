package deploy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallRefusesLinkedPathsBeforeWriting(t *testing.T) {
	for _, path := range []string{"etc", "data", ".rhumb-placed", ".rhumb-backup", "compose.yaml"} {
		t.Run(path, func(t *testing.T) {
			dir, out := t.TempDir(), t.TempDir()
			b := buildPlaced(t, dir, []string{"etc/app"})
			if err := os.Symlink(out, filepath.Join(dir, path)); err != nil {
				t.Fatal(err)
			}
			env := []string{"COMPOSE=" + fakeCompose(t, t.TempDir()), "PATH=" + fakeDocker(t) + ":" + os.Getenv("PATH")}
			log, err := ctlRun(t, b, env, "install", "--accept-external-storage")
			if err == nil || !strings.Contains(log, filepath.Join(dir, path)) {
				t.Fatalf("expected path refusal: %v %s", err, log)
			}
			for d, want := range map[string]int{dir: 1, out: 0} {
				if files, e := os.ReadDir(d); e != nil || len(files) != want {
					t.Fatalf("unexpected writes %v %v", files, e)
				}
			}
		})
	}
}

func TestComposePrivateAndBackupPreserved(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(t.TempDir(), "config")
	b := buildPlaced(t, dir, []string{p})
	env := []string{"COMPOSE=" + fakeCompose(t, t.TempDir()), "PATH=" + fakeDocker(t) + ":" + os.Getenv("PATH")}
	if log, e := ctlRun(t, b, env, "install", "--accept-external-storage"); e != nil {
		t.Fatal(e, log)
	}
	for _, d := range []string{dir, b} {
		if info, e := os.Stat(filepath.Join(d, "compose.yaml")); e != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("compose permissions %v %v", info, e)
		}
	}
	writeGoldenInput(t, p, []byte("old"), 0600)
	writeGoldenInput(t, p+".bak", []byte("keep"), 0600)
	if log, e := ctlRun(t, b, env, "install", "--accept-external-storage"); e != nil {
		t.Fatal(e, log)
	}
	if readString(t, p) != "x\n" || readString(t, p+".bak") != "keep" {
		t.Fatal("blocked by, or changed, a file beside the target")
	}
	kept := filepath.Join(dir, ".rhumb-backup")
	if info, e := os.Stat(kept); e != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("backup directory permissions %v %v", info, e)
	}
	kept = filepath.Join(kept, ".rhumb-external", p)
	if info, e := os.Stat(kept); e != nil || info.Mode().Perm() != 0600 || readString(t, kept) != "old" {
		t.Fatalf("backup %v %v", info, e)
	}
}

func TestShippedRefusesLinks(t *testing.T) {
	for _, root := range []bool{true, false} {
		dir := t.TempDir()
		p := filepath.Join(dir, "app")
		target := t.TempDir()
		if !root {
			if e := os.Mkdir(p, 0700); e != nil {
				t.Fatal(e)
			}
			p = filepath.Join(p, "file")
			target = filepath.Join(target, "file")
			writeGoldenInput(t, target, []byte("private"), 0600)
		}
		if e := os.Symlink(target, p); e != nil {
			t.Fatal(e)
		}
		if files, e := shipped("app", dir); e == nil || len(files) != 0 {
			t.Fatal("link exported")
		}
	}
}

func TestCertificateBoundaries(t *testing.T) {
	defs := t.TempDir()
	def := filepath.Join(defs, "example-client.yaml")
	for _, key := range []string{"../outside", "/outside", "tls/full.pem", "tls/key.pem"} {
		writeGoldenInput(t, def, []byte("binary: {name: app, path: /bin/sh}\ncommand: [/bin/sh]\nself_signed: {cert: tls/full.pem, key: "+key+"}\n"), 0600)
		_, e := LoadService("example-client", defs)
		if (e == nil) != (key == "tls/key.pem") {
			t.Fatalf("%s: %v", key, e)
		}
	}
	for _, link := range []bool{true, false} {
		dst := filepath.Join(t.TempDir(), "bundle")
		if e := Build(writeExport(t), dst, Options{Services: defs, Platform: "darwin/arm64"}); e != nil {
			t.Fatal(e)
		}
		tls := filepath.Join(dst, "mnt/var/tls")
		if e := os.MkdirAll(filepath.Dir(tls), 0700); e != nil {
			t.Fatal(e)
		}
		if link {
			outside := t.TempDir()
			if e := os.Symlink(outside, tls); e != nil {
				t.Fatal(e)
			}
			tls = outside
		} else if e := os.Mkdir(tls, 0700); e != nil {
			t.Fatal(e)
		}
		key := filepath.Join(tls, "key.pem")
		writeGoldenInput(t, key, []byte("keep"), 0600)
		log, e := ctlRun(t, dst, nil, "install")
		if e == nil || !strings.Contains(log, "tls") && !strings.Contains(log, "incomplete certificate pair") {
			t.Fatal(e, log)
		}
		if readString(t, key) != "keep" || lexists(filepath.Join(tls, "full.pem")) {
			t.Fatal("modified pair")
		}
	}
}

func TestOwnershipOnlyTouchesDeclaredPaths(t *testing.T) {
	dir, bin := t.TempDir(), t.TempDir()
	b := buildChangesBundle(t, dir, ", owner: \"1883:1883\"", "")
	mount := filepath.Join(dir, "conf")
	if e := os.Mkdir(mount, 0700); e != nil {
		t.Fatal(e)
	}
	data := filepath.Join(mount, "data")
	writeGoldenInput(t, data, []byte("keep"), 0600)
	calls := filepath.Join(bin, "calls")
	writeGoldenInput(t, filepath.Join(bin, "id"), []byte("#!/bin/sh\necho 0\n"), 0755)
	writeGoldenInput(t, filepath.Join(bin, "chown"), []byte("#!/bin/sh\necho \"$@\" >> "+shQuote(calls)+"\n"), 0755)
	env := []string{"COMPOSE=" + fakeCompose(t, t.TempDir()), "SUDO_UID=", "PATH=" + bin + ":" + fakeDocker(t) + ":" + os.Getenv("PATH")}
	if log, e := ctlRun(t, b, env, "install", "--accept-external-storage"); e != nil {
		t.Fatal(e, log)
	}
	want := "-h 1883:1883 " + mount + "\n"
	for _, name := range []string{"a.conf", "b.conf"} {
		want += "-h 1883:1883 " + filepath.Join(mount, name) + "\n"
	}
	if got := readString(t, calls); got != want || readString(t, data) != "keep" {
		t.Fatalf("ownership changes: %s", got)
	}
}

func TestHostRunRefusesRootBeforePayload(t *testing.T) {
	defs, bin := t.TempDir(), t.TempDir()
	dst := filepath.Join(t.TempDir(), "app")
	writeGoldenInput(t, filepath.Join(bin, "id"), []byte("#!/bin/sh\necho 0\n"), 0755)
	writeGoldenInput(t, filepath.Join(defs, "example-client.yaml"), []byte("binary: {name: app, path: /bin/true}\ncommand: [/bin/true]\n"), 0600)
	if e := Build(writeExport(t), dst, Options{Services: defs, Platform: "linux/amd64", InstallRoot: t.TempDir()}); e != nil {
		t.Fatal(e)
	}
	log, e := ctlRun(t, dst, []string{"SUDO_USER=alice", "PATH=" + bin + ":" + os.Getenv("PATH")}, "run")
	if e == nil || !strings.Contains(log, "run requires a non-root user") {
		t.Fatal(e, log)
	}
}

func TestControlHardLinkCannotAppendOutsideInstance(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "instance")
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	b := buildChangesBundle(t, dir, "", "")
	target := filepath.Join(root, "outside")
	writeGoldenInput(t, target, []byte("keep"), 0600)
	control := filepath.Join(dir, ".rhumb-changed")
	if e := os.Link(target, control); e != nil {
		t.Fatal(e)
	}
	env := []string{"COMPOSE=" + fakeCompose(t, t.TempDir()), "PATH=" + fakeDocker(t) + ":" + os.Getenv("PATH")}
	log, e := ctlRun(t, b, env, "install", "--accept-external-storage")
	if e == nil || !strings.Contains(log, control) || readString(t, target) != "keep" {
		t.Fatal(e, log)
	}
}
