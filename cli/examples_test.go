package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/deploy"
)

// examplesRoot is examples/conf with a secrets store generated beside it, so
// a test renders the example inventory the way `rhumb export` would.
// internal/conf/validate checks the same tree loads, derives and validates;
// this one checks it renders, which is the half a broken template breaks.
func examplesRoot(t *testing.T) (root, secretsDir string) {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("no caller information")
	}
	root = filepath.Join(filepath.Dir(file), "..", "examples", "conf")
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("examples/conf: %v", err)
	}
	secretsDir = t.TempDir()

	var out bytes.Buffer
	if err := Call(strings.NewReader(""), &out, io.Discard, []string{"secret", "sync"}, Values{"yes": {"true"}}, Settings{Root: root, Secrets: secretsDir}); err != nil {
		t.Fatalf("secret sync: %v\n%s", err, out.String())
	}
	return root, secretsDir
}

// renderExamples exports every target the example inventory holds and returns
// the rendered files by the path they were written under.
func renderExamples(t *testing.T) map[string]string {
	t.Helper()
	root, secretsDir := examplesRoot(t)
	dest := t.TempDir()

	var out bytes.Buffer
	if err := Call(strings.NewReader(""), &out, io.Discard, []string{"export", "*"}, Values{"to": {dest}, "yes": {"true"}}, Settings{Root: root, Secrets: secretsDir}); err != nil {
		t.Fatalf("export: %v\n%s", err, out.String())
	}

	files := map[string]string{}
	for _, path := range filesUnder(t, dest) {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		rel, err := filepath.Rel(dest, path)
		if err != nil {
			t.Fatal(err)
		}
		files[filepath.ToSlash(rel)] = string(data)
	}
	if len(files) == 0 {
		t.Fatal("the example inventory rendered nothing")
	}
	return files
}

// exampleFile is the one rendered file whose path ends in suffix.
func exampleFile(t *testing.T, files map[string]string, suffix string) string {
	t.Helper()
	var found []string
	for path := range files {
		if strings.HasSuffix(path, suffix) {
			found = append(found, path)
		}
	}
	switch len(found) {
	case 1:
		return files[found[0]]
	case 0:
		paths := make([]string, 0, len(files))
		for path := range files {
			paths = append(paths, path)
		}
		t.Fatalf("no rendered file ends in %q; rendered %v", suffix, paths)
	default:
		t.Fatalf("%d rendered files end in %q: %v", len(found), suffix, found)
	}
	return ""
}

// TestExamples_EveryTargetRenders is the other half of
// internal/conf/validate's example test: a tree that loads and validates can
// still hold a template that will not run, and a broken example is worse than
// none, since examples/conf is what a reader copies.
func TestExamples_EveryTargetRenders(t *testing.T) {
	files := renderExamples(t)
	for path, content := range files {
		if strings.TrimSpace(content) == "" {
			t.Errorf("%s rendered empty", path)
		}
	}
}

// TestExamples_HysteriaMasqueradeComesFromTheInstance pins
// docs/export.md#two-kinds-of-defaults over the whole pipeline: the
// example server sets masquerade_url in its instance's values, and that is
// what reaches the rendered file — not the service default it overrides.
func TestExamples_HysteriaMasqueradeComesFromTheInstance(t *testing.T) {
	files := renderExamples(t)
	got := exampleFile(t, files, "hy2-sea01/config.yaml")

	if !strings.Contains(got, "url: https://www.example.com/") {
		t.Errorf("rendered config.yaml does not carry the instance's masquerade_url:\n%s", got)
	}
	if strings.Contains(got, "https://example.org/") {
		t.Errorf("rendered config.yaml still carries the service's default masquerade_url:\n%s", got)
	}
	// A default the instance does not override still stands.
	if !strings.Contains(got, "cert: /etc/hysteria/tls/fullchain.pem") {
		t.Errorf("rendered config.yaml lost a default the instance did not override:\n%s", got)
	}
}

// TestExamples_MicrobinAdminIsNotBasicAuth pins that the two switches are two
// things: the example instance opens the administrative interface and leaves
// site-wide basic auth off, and the rendered file says exactly that.
func TestExamples_MicrobinAdminIsNotBasicAuth(t *testing.T) {
	files := renderExamples(t)
	got := exampleFile(t, files, "microbin-sea01/server.env")

	for _, want := range []string{
		"MICROBIN_ADMIN_USERNAME=webadmin",
		"MICROBIN_ADMIN_PASSWORD=",
		"MICROBIN_UPLOADER_PASSWORD=",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("rendered server.env has no %s:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{
		"MICROBIN_BASIC_AUTH_USERNAME=",
		"MICROBIN_BASIC_AUTH_PASSWORD=",
	} {
		if strings.Contains(got, unwanted) {
			t.Errorf("rendered server.env carries %s though auth_enabled is false:\n%s", unwanted, got)
		}
	}
}

// TestExamples_ExportsDialThePortsPublishedName pins
// docs/inventory.md#the-name-a-port-is-published-at from the client
// side: two services on one node answer to names of their own, and each
// export writes its service's name rather than the node's address.
func TestExamples_ExportsDialThePortsPublishedName(t *testing.T) {
	files := renderExamples(t)
	for suffix, want := range map[string]string{
		"phone-sea-01-ss-ssserver-link/share.txt":            "@ss.example.net:38250#",
		"laptop-sea-01-ss-ssserver-json-singbox/config.json": `"server": "ss.example.net"`,
		"phone-sea-01-hy2-hysteria2-link/share.txt":          "@hy2.example.net:443/",
	} {
		got := exampleFile(t, files, suffix)
		if !strings.Contains(got, want) {
			t.Errorf("%s does not carry %q:\n%s", suffix, want, got)
		}
		if strings.Contains(got, "sea1.example.net") {
			t.Errorf("%s still carries the node's address:\n%s", suffix, got)
		}
	}
}

// TestExamples_ProfilesListenWhereTheirValuesSay pins
// docs/inventory.md#a-device-with-several-profiles: the example laptop's
// profile for a person renders from the export and listens where its values
// say; the profile that runs sslocal is one sslocal process, rendered by the
// service, listening on its own ports.
func TestExamples_ProfilesListenWhereTheirValuesSay(t *testing.T) {
	files := renderExamples(t)
	for suffix, want := range map[string]string{
		"laptop-sea-01-ss-ssserver-json-singbox/config.json": `"local_port": 2080`,
		"laptop/sslocal/laptop-browser/config.json":          `"local_port": 1080`,
	} {
		if got := exampleFile(t, files, suffix); !strings.Contains(got, want) {
			t.Errorf("%s does not carry %q:\n%s", suffix, want, got)
		}
	}
}

// TestExamples_ContainerisedInstanceComposesFromItsManifest is a
// docker.yaml service end to end: the example MicroBin runs in a container,
// so its manifest says how, and the compose file is generated from that
// manifest alone. The port mapping in it is derived — the port is entered
// only by the Caddy on its own machine, so it publishes on loopback — and
// the number is the same one the configuration was rendered from.
func TestExamples_ContainerisedInstanceComposesFromItsManifest(t *testing.T) {
	files := renderExamples(t)
	if _, ok := files["sea1/microbin/microbin-sea01/compose.yaml"]; ok {
		t.Error("a docker.yaml service rendered a compose.yaml of its own")
	}
	got := composeFromManifest(t, exampleFile(t, files, "microbin-sea01/manifest.yaml"))

	for _, want := range []string{
		"- 127.0.0.1:8080:8080/tcp",
		"image: danielszabo99/microbin:2.0.4",  // the service's docker.yaml defaults
		"- /srv/microbin-sea01/mnt/server.env", // the credential stays in the runtime file
		"target: /var/lib/microbin/data_dir",   // its state
	} {
		if !strings.Contains(got, want) {
			t.Errorf("composed file has no %q:\n%s", want, got)
		}
	}
	// The compose file carries no credential: what MicroBin's own
	// configuration holds does not cross into it.
	env := exampleFile(t, files, "microbin-sea01/server.env")
	for _, line := range strings.Split(env, "\n") {
		name, value, ok := strings.Cut(line, "=")
		if !ok || !strings.HasSuffix(name, "PASSWORD") || value == "" {
			continue
		}
		if strings.Contains(got, value) {
			t.Errorf("composed file carries %s from server.env", name)
		}
	}
}

// TestExamples_ScriptIsWrittenExecutable: the execute bit follows an output
// name ending in .sh, and nothing declares a mode. A rendered configuration
// carries credentials and keeps 0600.
func TestExamples_ScriptIsWrittenExecutable(t *testing.T) {
	root, secretsDir := examplesRoot(t)
	dest := t.TempDir()
	var out bytes.Buffer
	if err := Call(strings.NewReader(""), &out, io.Discard, []string{"export", "*"}, Values{"to": {dest}, "yes": {"true"}}, Settings{Root: root, Secrets: secretsDir}); err != nil {
		t.Fatalf("export: %v\n%s", err, out.String())
	}
	modes := map[string]os.FileMode{}
	for _, path := range filesUnder(t, dest) {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(path, "samba-nas/") {
			modes[filepath.Base(path)] = info.Mode().Perm()
		}
	}
	if modes["setup.sh"] != 0o700 || modes["smbpasswd"] != 0o600 {
		t.Errorf("modes = %v, want setup.sh 0700 and smbpasswd 0600", modes)
	}
}

// TestExamples_SambaRunsFromItsManifest: every file the container reads is
// mounted, and the port is published at the address clients dial.
func TestExamples_SambaRunsFromItsManifest(t *testing.T) {
	files := renderExamples(t)
	manifest := exampleFile(t, files, "samba-nas/manifest.yaml")
	if !strings.Contains(manifest, "setup: setup.sh\n") {
		t.Errorf("the manifest runs no setup script:\n%s", manifest)
	}
	got := composeFromManifest(t, manifest)
	for _, want := range []string{
		"container_name: ser.samba", ":445:445/tcp", "PASSDB_FILE: /config/smbpasswd",
		"target: /config/smb.conf", "target: /config/smbpasswd", "target: /config/groups.txt", "target: /config/users.txt",
		"source: /mnt/vault",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("composed file has no %q:\n%s", want, got)
		}
	}
}

// TestExamples_ServiceWritingSeveralFilesRendersEachOne is the multi-file
// service end to end: Samba reads its configuration and its account table,
// and both come out of one render of one instance. A program reading two
// files is one service, so the accounts a share names and the accounts the
// table holds are written from the same facts in one pass and cannot
// disagree.
func TestExamples_ServiceWritingSeveralFilesRendersEachOne(t *testing.T) {
	files := renderExamples(t)

	conf := exampleFile(t, files, "samba-nas/smb.conf")
	table := exampleFile(t, files, "samba-nas/smbpasswd")

	// The service names accounts by person, so the account the share
	// admits, the one the table holds and the POSIX user that owns the
	// files are one name.
	for _, want := range []string{"valid users = alice carol\n", "path = /mnt/vault/00-vault"} {
		if !strings.Contains(conf, want) {
			t.Errorf("rendered smb.conf has no %q:\n%s", want, conf)
		}
	}
	if !strings.HasPrefix(table, "alice:3001:") {
		t.Errorf("rendered smbpasswd does not open with the account and its uid:\n%s", table)
	}
	// Samba parses each line by position: no LM hash, an uppercase NT hash,
	// the flags of an enabled account and a nonzero change time.
	for _, line := range strings.Split(strings.TrimSpace(table), "\n") {
		f := strings.Split(line, ":")
		if len(f) != 7 || f[2] != strings.Repeat("X", 32) || len(f[3]) != 32 || f[3] != strings.ToUpper(f[3]) ||
			f[4] != "[U          ]" || f[5] != "LCT-5E0BE100" || f[6] != "" {
			t.Errorf("smbpasswd line %q does not have Samba's layout", line)
		}
	}
	if strings.Contains(conf+table, "alice-default") {
		t.Errorf("an account carries the credential's name though the service names accounts by person")
	}

	// A home directory belongs to a person. Samba's own [homes] resolves
	// it per user, and %S is the name they logged in with.
	if !strings.Contains(conf, "path = /mnt/vault/11-home/%S\n") {
		t.Errorf("rendered smb.conf has no [homes] directory:\n%s", conf)
	}
}

// TestExamples_TheAccountTableHoldsNoPlaintext is why the table is rendered
// at all rather than the passwords being written into the deployment: what
// reaches the file server is the NT hash, which is what the protocol proves
// knowledge of, and the plaintext stays in the secret store on the machine
// that hands it to a person.
func TestExamples_TheAccountTableHoldsNoPlaintext(t *testing.T) {
	_, secretsDir := examplesRoot(t)
	secret, err := os.ReadFile(filepath.Join(secretsDir, "nas/samba-nas", "smb", "alice", "default"))
	if err != nil {
		t.Fatalf("reading alice's credential: %v", err)
	}
	if len(secret) == 0 {
		t.Fatal("alice's credential is empty, so this test would pass for the wrong reason")
	}

	files := renderExamples(t)
	for _, name := range []string{"samba-nas/smb.conf", "samba-nas/smbpasswd", "samba-nas/users.txt", "samba-nas/manifest.yaml"} {
		if strings.Contains(exampleFile(t, files, name), string(secret)) {
			t.Errorf("%s carries the plaintext credential", name)
		}
	}
}

// A profile naming the program that runs it is deployed, so its export
// carries a manifest; a profile without one is for a person, and has none.
func TestExamples_ProfileThatRunsWritesAManifest(t *testing.T) {
	files := renderExamples(t)
	got := exampleFile(t, files, "laptop/sslocal/laptop-browser/manifest.yaml")
	for _, want := range []string{"instance: laptop-browser", "service: sslocal", "runtime: host", "profile: browser", "- sea-01-ss", "- path: config.json"} {
		if !strings.Contains(got, want) {
			t.Errorf("manifest does not carry %q:\n%s", want, got)
		}
	}
	for path := range files {
		if strings.HasSuffix(path, "laptop-sea-01-ss-ssserver-json-singbox/manifest.yaml") {
			t.Errorf("singbox profile names no program, yet wrote %s", path)
		}
	}
}

// The limits of a profile reach the manifest of the program it runs; a
// profile that runs none has nothing to limit.
func TestExamples_ProfileLimits(t *testing.T) {
	source, secretsDir := examplesRoot(t)
	root := filepath.Join(t.TempDir(), "conf")
	if err := os.CopyFS(root, os.DirFS(source)); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "nodes", "alice", "laptop.yaml")
	original, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	limit := func(after string) {
		t.Helper()
		text := strings.Replace(string(original), after, after+"    limits: {memory: 256m}\n", 1)
		if text == string(original) {
			t.Fatalf("no %q in the example", after)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	call := func(args []string, values Values) (string, error) {
		var out bytes.Buffer
		err := Call(strings.NewReader(""), &out, io.Discard, args, values, Settings{Root: root, Secrets: secretsDir})
		return out.String(), err
	}

	limit("    runs: sslocal\n")
	dest := t.TempDir()
	if out, err := call([]string{"export", "node:laptop"}, Values{"to": {dest}, "yes": {"true"}}); err != nil {
		t.Fatalf("export: %v\n%s", err, out)
	}
	found, err := filepath.Glob(filepath.Join(dest, "*", "*", "laptop-browser", "manifest.yaml"))
	if err != nil || len(found) != 1 {
		t.Fatalf("manifests: %v, %v", found, err)
	}
	if data, err := os.ReadFile(found[0]); err != nil || !strings.Contains(string(data), "limits:\n  memory: 256m\n") {
		t.Errorf("manifest carries no limits: %s, %v", data, err)
	}

	limit("  singbox:\n    export: json\n")
	if out, err := call([]string{"check"}, nil); err == nil || !strings.Contains(out, "limits are for a program that runs") {
		t.Errorf("check: %v\n%s", err, out)
	}
}

// Every example a program runs from becomes a bundle, as its node declares it.
func TestExamples_EveryManifestBuildsABundle(t *testing.T) {
	export, defs := t.TempDir(), t.TempDir()
	var dirs []string
	for path, content := range renderExamples(t) {
		file := filepath.Join(export, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if filepath.Base(file) == bundle.ManifestFile {
			dirs = append(dirs, filepath.Dir(file))
		}
	}
	if len(dirs) == 0 {
		t.Fatal("no example has a manifest")
	}
	for _, dir := range dirs {
		m, err := bundle.Read(dir)
		if err != nil {
			t.Fatal(err)
		}
		// The examples hold no deploy definitions; this one starts nothing.
		definition := "binary: {name: example, path: /opt/example/bin/example}\ncommand: ['{bin}/example']\n"
		if err := os.WriteFile(filepath.Join(defs, m.Service+".yaml"), []byte(definition), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := deploy.Build(dir, filepath.Join(t.TempDir(), "bundle"), deploy.Options{Services: defs}); err != nil {
			t.Errorf("%s/%s: %v", m.Node, m.Instance, err)
		}
	}
}
