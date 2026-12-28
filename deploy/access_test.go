package deploy

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
)

// accessCase is an instance with one configuration file, below a mount, and what else
// its manifest says.
type accessCase struct {
	user, mode, dirMode, mount string // dirMode and mount as the manifest writes them
	files, mounts, container   string // further lines
	top                        string
}

func (c accessCase) manifest(dir string) string {
	out := `schema: 1
node: host-a
instance: app-01
service: app
runtime: docker
files:
  - {path: conf/app.conf, place: mnt/conf/app.conf, mode: "` + c.mode + `"}
` + c.files + `container:
  dir: ` + dir + `
  name: srv.app
  hostname: srv.app
  image: example:1
  mounts:
    - {source: ` + dir + `/mnt/conf, target: /etc/app, create: true` + c.mount + c.dirMode + `}
` + strings.ReplaceAll(c.mounts, "DIR", dir) + c.container
	if c.user != "" {
		out += "  user: \"" + c.user + "\"\n"
	}
	return out + c.top
}

const (
	readOnly  = ", ro: true"
	closedDir = `, mode: "0700"`
	stateDir  = "    - {source: DIR/mnt/data, target: /data, create: true, state: true}\n"
	stranger  = "4242:4242"
)

func self() string { return strconv.Itoa(os.Getuid()) + ":" + strconv.Itoa(os.Getgid()) }

// buildAccess builds the bundle of c, for the instance in dir.
func buildAccess(t *testing.T, dir string, c accessCase) string {
	t.Helper()
	src, text := t.TempDir(), c.manifest(dir)
	m, err := bundle.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range m.Files {
		p := filepath.Join(src, f.Path)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		writeGoldenInput(t, p, []byte("NAME=one\n"), 0o600)
	}
	writeGoldenInput(t, filepath.Join(src, bundle.ManifestFile), []byte(text), 0o600)
	dst := filepath.Join(t.TempDir(), "b")
	if err := Build(src, dst, Options{}); err != nil {
		t.Fatal(err)
	}
	return dst
}

func accessEnv(t *testing.T, dir string) []string {
	t.Helper()
	return []string{"COMPOSE=" + fakeCompose(t, filepath.Dir(dir)), "PATH=" + fakeDocker(t) + ":" + os.Getenv("PATH")}
}

func modeOf(t *testing.T, name string) os.FileMode {
	t.Helper()
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func instanceDir(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(root, "app")
}

// A program that could not read its files or write its data stops the install before
// anything changes, and what it prints says what to do.
func TestAccessPreflight(t *testing.T) {
	const sudoOnce = "\n  sudo '"
	for _, tc := range []struct {
		name string
		c    accessCase
		want []string // none when it goes on
	}{
		{"a closed file of another user", accessCase{user: stranger, mode: "0600", mount: readOnly, dirMode: closedDir},
			[]string{"runs as uid 4242 and could not read", "mode 0600, of ", "/mnt/conf/app.conf", `mode: "0644"`, `owner: "4242:4242"`}},
		{"an open file in a closed directory", accessCase{user: stranger, mode: "0644", mount: readOnly, dirMode: closedDir}, []string{"could not read"}},
		{"a mode without its zero", accessCase{user: stranger, mode: "600", mount: readOnly}, []string{"mode 0600, of "}},
		{"an open mode without its zero", accessCase{user: stranger, mode: "644", mount: readOnly}, nil},
		{"an open file", accessCase{user: stranger, mode: "0644", mount: readOnly}, nil},
		{"a closed file of its own", accessCase{user: self(), mode: "0600", mount: readOnly, dirMode: closedDir}, nil},
		{"a file its group reads", accessCase{user: "4242:" + strconv.Itoa(os.Getgid()), mode: "0640", mount: readOnly}, nil},
		{"the user of the image", accessCase{mode: "0600", mount: readOnly, dirMode: closedDir, mounts: stateDir}, nil},
		{"a file mounted alone", accessCase{user: stranger, mode: "0644", mount: readOnly,
			files:  "  - {path: key, place: mnt/key, mode: \"0600\"}\n",
			mounts: "    - {source: DIR/mnt/key, target: /key, ro: true}\n"}, []string{"could not read", "/mnt/key"}},
		{"files no mount shows it", accessCase{user: stranger, mode: "0644", mount: readOnly,
			files:     "  - {path: app.env, place: mnt/app.env, mode: \"0600\"}\n  - {path: helper, place: helper, mode: \"0600\"}\n",
			container: "  env_files: [mnt/app.env]\n"}, nil},
		{"the superuser", accessCase{user: "0:0", mode: "0600", mount: readOnly, dirMode: closedDir, mounts: stateDir,
			container: "  superuser: it changes its user\n", top: "capabilities: [CAP_DAC_OVERRIDE]\ndrop_capabilities: all\n"}, nil},
		{"the superuser without its rights", accessCase{user: "0:0", mode: "0600", mount: readOnly, dirMode: closedDir,
			container: "  superuser: it changes its user\n", top: "drop_capabilities: all\n"}, []string{"(uid 0) and could not read"}},
		{"configuration it writes", accessCase{user: stranger, mode: "0644"}, []string{"is to write into its configuration", `owner: "4242:4242"`}},
		{"new data", accessCase{user: stranger, mode: "0644", mount: readOnly, mounts: stateDir},
			[]string{"could not write to its new data directories", "/mnt/data", sudoOnce, "/ctl' install\n", "Later installs need no root"}},
		{"data of its own", accessCase{user: self(), mode: "0644", mount: readOnly, mounts: stateDir}, nil},
	} {
		dir := instanceDir(t)
		out, err := ctlRun(t, buildAccess(t, dir, tc.c), accessEnv(t, dir), "install", "--yes")
		if (err == nil) != (len(tc.want) == 0) {
			t.Errorf("%s: %v\n%s", tc.name, err, out)
		}
		for _, want := range tc.want {
			if !strings.Contains(out, want) {
				t.Errorf("%s: it does not say %q\n%s", tc.name, want, out)
			}
		}
		if err != nil && (exists(dir) || exists(filepath.Join(filepath.Dir(dir), "calls")) || !strings.HasSuffix(out, "Nothing was changed.\n")) {
			t.Errorf("%s: it changed something, or does not say that it did not\n%s", tc.name, out)
		}
	}
}

// Data that is there and belongs to another user is left as it is, with the running
// container, and the commands to hand it over are printed ready to run.
func TestAccessPreflight_ExistingData(t *testing.T) {
	dir := filepath.Join(filepath.Dir(instanceDir(t)), "it's an app")
	data := filepath.Join(dir, "mnt", "data")
	if err := os.MkdirAll(data, 0o700); err != nil {
		t.Fatal(err)
	}
	open := accessCase{user: stranger, mode: "0644", mount: readOnly, mounts: stateDir}
	b := buildAccess(t, dir, open)
	out, err := ctlRun(t, b, accessEnv(t, dir), "install", "--yes")
	if err == nil || modeOf(t, data) != 0o700 || exists(filepath.Join(dir, "compose.yaml")) || exists(filepath.Join(filepath.Dir(dir), "calls")) {
		t.Fatalf("%v\n%s", err, out)
	}
	home, err := filepath.EvalSymlinks(b)
	if err != nil {
		t.Fatal(err)
	}
	ctl := "  " + shQuote(filepath.Join(home, "ctl"))
	if want := ctl + " stop\n  sudo chown -hR 4242:4242 " + shQuote(data) + "\n" + ctl + " install\n"; !strings.Contains(out, want) {
		t.Errorf("want\n%s\nin\n%s", want, out)
	}
	// What every user may write is enough: only the mode and the owner count.
	if err := os.Chmod(data, 0o777); err != nil {
		t.Fatal(err)
	}
	if out, err := ctlRun(t, b, accessEnv(t, dir), "install", "--yes"); err != nil || modeOf(t, data) != 0o777 {
		t.Errorf("%v\n%s", err, out)
	}
}

// Root gives new data to the program, and later installs, by root too, leave its owner.
func TestCtl_RootGivesNewDataToTheProgram(t *testing.T) {
	dir, bin := instanceDir(t), t.TempDir()
	b := buildAccess(t, dir, accessCase{user: stranger, mode: "0644", mount: readOnly, mounts: stateDir})
	calls := filepath.Join(bin, "calls")
	writeGoldenInput(t, filepath.Join(bin, "chown"), []byte("#!/bin/sh\necho \"$@\" >>"+shQuote(calls)+"\n"), 0o755)
	data := filepath.Join(dir, "mnt", "data")
	env := accessEnv(t, dir)
	env[len(env)-1] = strings.Replace(env[len(env)-1], "PATH=", "PATH="+bin+":", 1)
	env = asRoot(t, env...)
	if out, err := ctlRun(t, b, env, "install", "--yes"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got, want := readString(t, calls), "-h "+self()+" "+data+"\n-h "+stranger+" "+data+"\n"; !strings.Contains(strings.ReplaceAll(got, "-h "+self()+" "+filepath.Dir(data)+"\n", ""), want) {
		t.Errorf("the new directory did not go to the program last:\n%s", got)
	}
	if err := os.Remove(calls); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(data, 0o777); err != nil {
		t.Fatal(err)
	}
	if out, err := ctlRun(t, b, env, "install", "--yes"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := readString(t, calls); strings.Contains(got, data+"\n") {
		t.Errorf("a later install changed the owner of data:\n%s", got)
	}
}

// The directory of a mount has the mode its files ask for, whatever an earlier bundle
// gave it; data keeps its own.
func TestCtl_SetsTheModeOfConfigurationDirectories(t *testing.T) {
	dir := instanceDir(t)
	conf, data := filepath.Join(dir, "mnt", "conf"), filepath.Join(dir, "mnt", "data")
	closed := accessCase{user: self(), mode: "0600", mount: readOnly, dirMode: closedDir, mounts: stateDir}
	open := accessCase{user: self(), mode: "0644", mount: readOnly, mounts: stateDir}
	for i, step := range []struct {
		c         accessCase
		dir, file os.FileMode
	}{{closed, 0o700, 0o600}, {open, 0o755, 0o644}, {closed, 0o700, 0o600}} {
		if out, err := ctlRun(t, buildAccess(t, dir, step.c), accessEnv(t, dir), "install", "--yes"); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if got := modeOf(t, conf); got != step.dir {
			t.Errorf("step %d: the directory has mode %o, want %o", i, got, step.dir)
		}
		if got := modeOf(t, filepath.Join(conf, "app.conf")); got != step.file {
			t.Errorf("step %d: the file has mode %o, want %o", i, got, step.file)
		}
		if i == 0 {
			if err := os.Chmod(data, 0o750); err != nil {
				t.Fatal(err)
			}
		} else if got := modeOf(t, data); got != 0o750 {
			t.Errorf("step %d: install set the mode of data to %o", i, got)
		}
	}
}

// A directory of another user, which install could not manage, stops it before it starts.
func TestAccessPreflight_ForeignConfigurationDirectory(t *testing.T) {
	dir, bin := instanceDir(t), t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "mnt", "conf"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Whoever installs is somebody else than who made the directory.
	writeGoldenInput(t, filepath.Join(bin, "id"), []byte("#!/bin/sh\ncase $* in -u) echo 4243 ;; -g) echo 4243 ;; *) exit 1 ;; esac\n"), 0o755)
	env := accessEnv(t, dir)
	env[len(env)-1] = strings.Replace(env[len(env)-1], "PATH=", "PATH="+bin+":", 1)
	c := accessCase{mode: "0600", mount: readOnly, dirMode: closedDir}
	out, err := ctlRun(t, buildAccess(t, dir, c), env, "install", "--yes")
	if err == nil || !strings.Contains(out, "sudo chown 4243:4243 "+shQuote(filepath.Join(dir, "mnt", "conf"))) || exists(filepath.Join(dir, "compose.yaml")) {
		t.Errorf("%v\n%s", err, out)
	}
}

// Opening a file is no advice while the directory that is to protect it is open too.
func TestAccessPreflight_ClosesTheRuntimeDirectoryFirst(t *testing.T) {
	for _, mode := range []os.FileMode{0o700, 0o755} {
		dir := instanceDir(t)
		root := filepath.Join(dir, "mnt")
		if err := os.MkdirAll(root, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(root, mode); err != nil {
			t.Fatal(err)
		}
		c := accessCase{user: stranger, mode: "0600", mount: readOnly, dirMode: closedDir}
		out, err := ctlRun(t, buildAccess(t, dir, c), accessEnv(t, dir), "install", "--yes")
		if told := strings.Contains(out, "\n  chmod 700 "+shQuote(root)+"\n"); err == nil || told != (mode != 0o700) || modeOf(t, root) != mode {
			t.Errorf("%o: %v, told %v\n%s", mode, err, told, out)
		}
	}
}

// The warning about an open runtime directory comes last, and nothing is changed.
func TestCtl_WarnsOfAnOpenRuntimeDirectory(t *testing.T) {
	dir := instanceDir(t)
	root := filepath.Join(dir, "mnt")
	b := buildAccess(t, dir, accessCase{mode: "0644", mount: readOnly})
	for _, mode := range []os.FileMode{0o700, 0o755, 0o710} {
		if exists(root) {
			if err := os.Chmod(root, mode); err != nil {
				t.Fatal(err)
			}
		}
		out, err := ctlRun(t, b, accessEnv(t, dir), "install", "--yes")
		if err != nil || modeOf(t, root) != mode {
			t.Fatalf("%o: %v, now %o\n%s", mode, err, modeOf(t, root), out)
		}
		if warned := strings.HasSuffix(out, "\n  chmod 700 "+shQuote(root)+"\n"); warned != (mode != 0o700) {
			t.Errorf("%o: warned %v\n%s", mode, warned, out)
		}
	}
}

// An owned mount is judged by its owner. Install itself needs root there, so this asks
// what ctl compares.
func TestAccessOf_Owner(t *testing.T) {
	c := accessCase{user: stranger, mode: "0600", mount: `, owner: "4242:4242"`, dirMode: closedDir}
	m, err := bundle.Parse([]byte(c.manifest("/srv/app")))
	if err != nil {
		t.Fatal(err)
	}
	a := accessOf(m)
	want := "[{/srv/app/mnt/conf/app.conf 0600 0700 4242 4242}] [{/srv/app/mnt/conf 0700  4242 4242}] []"
	if got := fmt.Sprint(a.Reads, a.Writes, a.Placed); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// In a virtual machine the machine's owners do not decide what a container reads.
func TestAccessPreflight_VirtualMachine(t *testing.T) {
	dir, bin := instanceDir(t), t.TempDir()
	writeGoldenInput(t, filepath.Join(bin, "uname"), []byte("#!/bin/sh\necho Darwin\n"), 0o755)
	env := accessEnv(t, dir)
	env[len(env)-1] = strings.Replace(env[len(env)-1], "PATH=", "PATH="+bin+":", 1)
	c := accessCase{user: stranger, mode: "0600", mount: readOnly, dirMode: closedDir, mounts: stateDir}
	if out, err := ctlRun(t, buildAccess(t, dir, c), env, "install", "--yes"); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}

// A check makes the directories it mounts, so it stops where install does and leaves no
// data directory of the wrong user behind.
func TestAccessPreflight_Check(t *testing.T) {
	dir := instanceDir(t)
	c := accessCase{user: stranger, mode: "0644", mount: readOnly, mounts: stateDir, container: "  check: [app, --check]\n"}
	out, err := ctlRun(t, buildAccess(t, dir, c), accessEnv(t, dir), "check")
	if err == nil || !strings.Contains(out, "new data directories") || exists(dir) {
		t.Errorf("%v\n%s", err, out)
	}
}

// Rights somebody gave the directory of a writable mount, so that the program can write
// there, survive an install and count.
func TestCtl_KeepsAWidenedDirectory(t *testing.T) {
	for _, user := range []string{"", stranger} {
		dir := instanceDir(t)
		conf := filepath.Join(dir, "mnt", "conf")
		if err := os.MkdirAll(conf, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(conf, 0o777); err != nil {
			t.Fatal(err)
		}
		out, err := ctlRun(t, buildAccess(t, dir, accessCase{user: user, mode: "0644"}), accessEnv(t, dir), "install", "--yes")
		if err != nil || modeOf(t, conf) != 0o777 {
			t.Errorf("user %q: %v, mode %o\n%s", user, err, modeOf(t, conf), out)
		}
	}
}
