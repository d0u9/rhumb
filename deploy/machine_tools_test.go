package deploy

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/hostprogram"
)

// An install that would come to need a program the machine lacks stops first, with all
// of them, and one that needs none of them now goes on.
func TestMachineTools(t *testing.T) {
	const release = "binary:\n  name: app\n  release: {version: '1', url: 'https://example.com/app-{version}.tar.xz', targets: {darwin/arm64: x}}\ncommand: ['{bin}/app']\n"
	for _, tc := range []struct {
		name, definition, before string
		present                  []string
		want                     string
	}{
		{"nothing is there", release, "bin_have() { return 1; }\ntar() { return 127; }", nil, "not on $PATH: curl tar. Nothing"},
		{"an unpacker of its own", release, "bin_have() { return 1; }\ntar() { echo 'tar (GNU tar) 1.35'; }", []string{"curl", "tar"}, "not on $PATH: xz. Nothing"},
		{"a tar that unpacks alone", release, "bin_have() { return 1; }\ntar() { echo 'bsdtar 3.5'; }", []string{"curl", "tar"}, ""},
		{"the program is there", release, "bin_have() { return 0; }\ntar() { echo 'tar (GNU tar) 1.35'; }", nil, ""},
		{"a certificate to make", "binary: {name: app, path: /opt/app}\ncommand: [/opt/app]\nself_signed: {cert: a.pem, key: a.key}\n", "", nil, "not on $PATH: openssl. Nothing"},
	} {
		defs, src := t.TempDir(), writeExport(t)
		writeGoldenInput(t, filepath.Join(defs, "example-client.yaml"), []byte(tc.definition), 0o600)
		dst := filepath.Join(t.TempDir(), "b")
		if err := Build(defined(t, src, defs), dst, Options{Platform: "darwin/arm64", Download: DownloadInstall}); err != nil {
			t.Fatal(tc.name, err)
		}
		shell := regexp.MustCompile(`(?ms)^check_tools\(\) \{.*?^\}\n`).FindString(readString(t, filepath.Join(dst, "ctl")))
		here := t.TempDir()
		if err := os.Mkdir(filepath.Join(here, "mnt"), 0o700); err != nil {
			t.Fatal(err)
		}
		writeGoldenInput(t, filepath.Join(here, "mnt/config.json"), []byte("cert: "+here+"/var/a.pem\n"), 0o600)
		present := " " + strings.Join(tc.present, " ") + " "
		script := "set -eu\nHERE=" + shQuote(here) + " ROOT=" + shQuote(here) + "\n" + tc.before +
			"\ncommand() { case " + shQuote(present) + " in *\" $2 \"*) return 0 ;; esac; return 1; }\n" + shell + "check_tools\necho WENT ON\n"
		out, err := runShell(t, script, nil)
		if (err == nil) != (tc.want == "") || !strings.Contains(out, tc.want) || tc.want == "" && out != "WENT ON\n" {
			t.Errorf("%s: %v\n%s", tc.name, err, out)
		}
	}
}

// The plan names what installing may need, before anyone is at the machine.
func TestDescribe_MachineTools(t *testing.T) {
	m, err := bundle.Read(goldenSrcOf(t, "example-client", "linux/amd64"))
	if err != nil {
		t.Fatal(err)
	}
	if plan := strings.Join(Describe(m, Options{Platform: "linux/amd64", Download: DownloadInstall}).Plan, "\n"); !strings.Contains(plan, "Installing may need on host: curl, tar, gzip") {
		t.Errorf("%s", plan)
	}
	if plan := strings.Join(Describe(m, Options{Platform: "linux/amd64", Download: DownloadBuild}).Plan, "\n"); strings.Contains(plan, "Installing may need") {
		t.Errorf("a program in the bundle needs no tool: %s", plan)
	}
}

func goldenSrcOf(t *testing.T, service, platform string) string {
	t.Helper()
	return defined(t, goldenSrc(t, goldenCase{service: service, platform: platform}), goldenDefs(t))
}

// The system packages of a service may bring what its install needs.
func TestMachineTools_AfterPackages(t *testing.T) {
	const release = "binary:\n  name: app\n  release: {version: '1', url: 'https://example.com/app', targets: {linux/amd64: x}}\ncommand: ['{bin}/app']\n"
	for packages, want := range map[string]string{
		"": "check_tools; check_label", "packages: {curl: {apt: {name: curl}, dnf: {name: curl}}}\n": "install_packages; check_tools; requires",
	} {
		defs := t.TempDir()
		writeGoldenInput(t, filepath.Join(defs, "example-client.yaml"), []byte(release+packages), 0o600)
		dst := filepath.Join(t.TempDir(), "b")
		if err := Build(installedIn(t, defined(t, writeExport(t), defs), "/srv/apps"), dst, Options{Platform: "linux/amd64", Download: DownloadInstall}); err != nil {
			t.Fatal(err)
		}
		ctl := readString(t, filepath.Join(dst, "ctl"))
		if !strings.Contains(ctl, want) || strings.Count(ctl, "check_tools;") != 1 {
			t.Errorf("%q: install lacks %q", packages, want)
		}
		// cmp is looked for once, with what the packages may bring.
		if early, late := strings.Contains(ctl, "for tool in awk cmp "), strings.Contains(ctl, "if true; then command -v cmp "); early == late || late != (packages != "") {
			t.Errorf("%q: cmp early %v, late %v", packages, early, late)
		}
		if strings.Contains(ctl, "Nothing but the system packages was changed") != (packages != "") {
			t.Errorf("%q: it does not say what changed", packages)
		}
	}
}

func TestDownloadTools(t *testing.T) {
	for url, want := range map[string]string{
		"app": "curl", "app.tar": "curl tar", "app.tgz": "curl tar gzip", "app.tar.bz2": "curl tar bzip2", "app.tar.XZ": "curl tar xz",
		"app.tar.lzma": "curl tar lzma", "app.tar.lz": "curl tar lzip", "app.tzst": "curl tar zstd", "app.tar.unknown": "curl tar",
	} {
		var names []string
		for _, tool := range downloadTools(hostprogram.Release{URL: "https://example.com/" + url}) {
			names = append(names, tool.Name)
		}
		if got := strings.Join(names, " "); got != want {
			t.Errorf("%s: %s, want %s", url, got, want)
		}
	}
}

// A minimal system lacks utilities without which ctl would take every file as changed:
// each kind of ctl stops before it does.
func TestBaseTools(t *testing.T) {
	host := filepath.Join(t.TempDir(), "b")
	c := goldenCase{service: "example-path", platform: "darwin/arm64"}
	if err := Build(defined(t, goldenSrc(t, c), goldenDefs(t)), host, goldenOptions(c)); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "app")
	for name, ctl := range map[string]string{"host": host, "container": buildChangesBundle(t, dir, "", "")} {
		text := readString(t, filepath.Join(ctl, "ctl"))
		_, rest, ok := strings.Cut(text, "\ncheck_base_tools() {")
		body, _, ended := strings.Cut(rest, "\nesac\n")
		body, call, called := strings.Cut(body, "\n}\ncase ")
		if !ok || !ended && !called || !strings.HasPrefix(call, "${1:-} in install | check) check_base_tools") {
			t.Fatalf("%s: ctl does not look for its tools", name)
		}
		for lacking, want := range map[string]string{"cmp": "not on $PATH: cmp. Nothing was changed", "awk sed": "not on $PATH: awk sed.", "none": ""} {
			script := "set -eu\ncommand() { case ' " + lacking + " ' in *\" $2 \"*) return 1 ;; esac; }\ncheck_base_tools() {" + body + "\n}\ncheck_base_tools\n"
			if out, err := runShell(t, script, nil); (err == nil) != (want == "") || !strings.Contains(out, want) {
				t.Errorf("%s without %s: %v\n%s", name, lacking, err, out)
			}
		}
	}
}
