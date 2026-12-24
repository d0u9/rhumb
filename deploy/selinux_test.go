package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The label check asks the machine's own tools; fakes answer for them here.
func TestInstallStopsWhereSELinuxBlocksTheProgram(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		name, enforce, label, dir, want string
	}{
		{"blocked", "1", "var_t", "", "'" + root + "/[^/]+/mnt/bin(/.*)?'"},
		{"blocked own dir", "1", "var_t", "/data/app.one", `'/data/app\.one/mnt/bin(/.*)?'`},
		{"allowed", "1", "bin_t", "", ""},
		{"permissive", "0", "var_t", "", ""},
		{"absent", "", "var_t", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src, defs, dst, bin := writeExport(t), t.TempDir(), filepath.Join(t.TempDir(), "b"), t.TempDir()
			program := filepath.Join(bin, "app")
			writeGoldenInput(t, program, []byte("#!/bin/sh\n"), 0755)
			writeGoldenInput(t, filepath.Join(defs, "example-client.yaml"), []byte("binary: {name: app, release: {github: example/app, version: '1', url: app, targets: {linux/amd64: x}}}\ncommand: ['{bin}/app']\n"), 0600)
			if tc.dir == "" {
				installedIn(t, src, root)
			} else {
				manifest := filepath.Join(src, "manifest.yaml")
				writeGoldenInput(t, manifest, []byte(readString(t, manifest)+"dir: "+tc.dir+"\n"), 0600)
			}
			if err := Build(defined(t, src, defs), dst, Options{Platform: "linux/amd64", Binary: program}); err != nil {
				t.Fatal(err)
			}
			prefix, _, ok := strings.Cut(readString(t, filepath.Join(dst, "ctl")), "\nOWNER=")
			check, rest, found := strings.Cut(readString(t, filepath.Join(dst, "ctl")), "\ncheck_label() {")
			body, _, ended := strings.Cut(rest, "\n}\n")
			if !ok || !found || !ended || check == "" {
				t.Fatal("ctl has no label check")
			}
			fs := t.TempDir()
			if tc.enforce != "" {
				writeGoldenInput(t, filepath.Join(fs, "enforce"), []byte(tc.enforce), 0600)
			}
			writeGoldenInput(t, filepath.Join(fs, "manager"), []byte("init_t"), 0600)
			script := prefix + "\ncheck_label() {" + body + "\n}\ncheck_label\necho passed\n"
			script = strings.NewReplacer(selinuxFS, fs, "/proc/1/attr/current", filepath.Join(fs, "manager")).Replace(script)
			file := filepath.Join(dst, "probe")
			writeGoldenInput(t, file, []byte(script), 0700)
			for name, text := range map[string]string{
				"matchpathcon":   "echo " + tc.label,
				"chcon":          "exit 0",
				"selinuxexeccon": "case " + tc.label + " in var_t) echo init_t;; *) echo service_t;; esac",
			} {
				writeGoldenInput(t, filepath.Join(bin, name), []byte("#!/bin/sh\n"+text+"\n"), 0755)
			}
			cmd := exec.Command("sh", file)
			cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
			out, err := cmd.CombinedOutput()
			if (err != nil) != (tc.want != "") || !strings.Contains(string(out), tc.want) || tc.want == "" && !strings.Contains(string(out), "passed") {
				t.Fatalf("%v: %s", err, out)
			}
		})
	}
}
