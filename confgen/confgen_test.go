package confgen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoad_DiscoversOneManifestPerService(t *testing.T) {
	root := t.TempDir()

	// A service is one program: hysteria2's server and the client that
	// reaches it are two directories, not two roles of one.
	writeFile(t, filepath.Join(root, ServicesDir, "hysteria2", ManifestFilename), `
secret:
  kind: base64
  bytes: 32
template: templates/server.yaml.tmpl
defaults: element
output: config.yaml
auth: per-principal
`)
	writeFile(t, filepath.Join(root, ServicesDir, "hysteria2", DefaultsFilename), "listen: :443\n")

	// An export sits inside the service it writes out, and the directories
	// that exist are the list: nothing in the manifest repeats them.
	writeFile(t, filepath.Join(root, ServicesDir, "hysteria2", ExportsDir, "link", ManifestFilename), `
template: templates/link.tmpl
defaults: document
output: share.txt
`)

	// A second service offering a form under the same name. The two are two
	// exports, which is why service and name travel together.
	writeFile(t, filepath.Join(root, ServicesDir, "ssserver", ManifestFilename), `
template: templates/config.json.tmpl
defaults: element
output: config.json
auth: per-principal
`)
	writeFile(t, filepath.Join(root, ServicesDir, "ssserver", ExportsDir, "link", ManifestFilename), `
template: templates/link.tmpl
defaults: element
output: share.txt
`)

	// A scratch folder without a manifest is skipped.
	writeFile(t, filepath.Join(root, ServicesDir, "scratch", "notes.yaml"), "todo: yes\n")

	got, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if len(got.Services) != 2 {
		t.Fatalf("Services = %d, want 2 (scratch should be skipped): %+v", len(got.Services), got.Services)
	}

	byName := map[string]Service{}
	for _, svc := range got.Services {
		if svc.Invalid {
			t.Fatalf("%s Broken = %q, want empty", svc.Name, problemMessage(got, svc.Dir, ManifestFilename))
		}
		byName[svc.Name] = svc
	}

	server := byName["hysteria2"].Manifest
	if server.Secret.Kind != "base64" || server.Secret.Bytes != 32 {
		t.Fatalf("Secret = %+v", server.Secret)
	}
	if server.Defaults != DefaultsElement {
		t.Fatalf("Defaults = %q, want %q", server.Defaults, DefaultsElement)
	}
	if server.Auth != AuthPerPrincipal {
		t.Fatalf("Auth = %q, want %q", server.Auth, AuthPerPrincipal)
	}
	if len(server.Exports) != 1 || server.Exports[0] != "link" {
		t.Fatalf("Exports = %v, want the ways this service is written out", server.Exports)
	}

	if len(got.Exports) != 2 {
		t.Fatalf("Exports = %+v, want one per service offering a link", got.Exports)
	}
	for _, def := range got.Exports {
		if def.Invalid {
			t.Fatalf("%s/%s Broken = %q, want empty", def.Service, def.Name, problemMessage(got, def.Dir, ManifestFilename))
		}
		if def.Name != "link" {
			t.Fatalf("Exports names = %+v, want both called link", got.Exports)
		}
		if def.Export.Output != "share.txt" {
			t.Fatalf("%s/%s Output = %q", def.Service, def.Name, def.Export.Output)
		}
	}
	if got.Exports[0].Service != "hysteria2" || got.Exports[1].Service != "ssserver" {
		t.Fatalf("Exports services = %q, %q, want them sorted by service", got.Exports[0].Service, got.Exports[1].Service)
	}
	if got.Exports[0].Dir != filepath.Join(ServicesDir, "hysteria2", ExportsDir, "link") {
		t.Fatalf("Dir = %q, want the export's own directory under its service", got.Exports[0].Dir)
	}
}

func TestLoad_BrokenManifestIsReportedNotFatal(t *testing.T) {
	root := t.TempDir()

	// Unknown key in the manifest.
	writeFile(t, filepath.Join(root, ServicesDir, "microbin", ManifestFilename), `
roles:
  server:
    template: templates/server.env.tmpl
    defaults: document
    output: server.env
    auth: none
    typo_field: oops
`)
	// A second, valid service, so one broken manifest does not abort discovery.
	writeFile(t, filepath.Join(root, ServicesDir, "shadowsocks-rust", ManifestFilename), `
secret:
  kind: base64
  bytes: 32
template: templates/config.json.tmpl
defaults: element
output: config.json
auth: per-principal
`)

	got, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(got.Services) != 2 {
		t.Fatalf("Services = %d, want 2", len(got.Services))
	}

	microbin := got.Services[0]
	if microbin.Name != "microbin" {
		t.Fatalf("Services[0].Name = %q, want microbin", microbin.Name)
	}
	if !microbin.Invalid {
		t.Fatal("Broken = empty, want unknown-field error")
	}
	if microbin.Manifest.Template != "" {
		t.Fatalf("Manifest = %+v, want nothing parsed out of a broken manifest", microbin.Manifest)
	}

	ss := got.Services[1]
	if ss.Invalid {
		t.Fatalf("shadowsocks-rust Broken = %q, want empty", problemMessage(got, ss.Dir, ManifestFilename))
	}
	if ss.Manifest.Template == "" {
		t.Fatalf("shadowsocks-rust Manifest = %+v, want a parsed one beside the broken service", ss.Manifest)
	}
}

// TestLoad_UnknownAuthIsBroken covers a role declaring an auth value that is
// neither per-principal nor none — `shared`, which this design once had.
// Without the check it would read as "not per-principal" and generate
// nothing, which is exactly what `none` says on purpose, so the manifest
// would be wrong and silent.
func TestLoad_UnknownAuthIsBroken(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ServicesDir, "microbin", ManifestFilename), `
auth: shared
template: templates/server.env.tmpl
defaults: document
output: server.env
`)

	got, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(got.Services) != 1 {
		t.Fatalf("Services = %d, want 1", len(got.Services))
	}
	if !strings.Contains(problemMessage(got, got.Services[0].Dir, ManifestFilename), `auth "shared"`) {
		t.Fatalf("Broken = %q, want it to name the unknown auth", problemMessage(got, got.Services[0].Dir, ManifestFilename))
	}
}

// TestLoad_UnknownUpstreamNameIsBroken covers a name rhumb does not
// understand. Skipping it would leave a template asking for a credential
// that is simply absent, and a file that renders and then fails to
// authenticate is harder to diagnose than a manifest that will not load.
func TestLoad_UnknownUpstreamNameIsBroken(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ServicesDir, "sslocal", ManifestFilename), `
auth: none
upstream:
  fingerprint: {}
template: templates/config.json.tmpl
defaults: element
output: config.json
`)

	got, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(got.Services) != 1 {
		t.Fatalf("Services = %d, want 1", len(got.Services))
	}
	if !strings.Contains(problemMessage(got, got.Services[0].Dir, ManifestFilename), `upstream "fingerprint"`) {
		t.Fatalf("Broken = %q, want it to name the unknown upstream", problemMessage(got, got.Services[0].Dir, ManifestFilename))
	}
}

// TestLoad_UpstreamSharedIsRead is the accepted spelling, on a service and
// on an export alike: an export carries a credential a person uses, so a
// protocol whose credential is half the server's needs it as much as the
// client program does.
func TestLoad_UpstreamSharedIsRead(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ServicesDir, "ssserver", ManifestFilename), `
auth: per-principal
template: templates/config.json.tmpl
defaults: element
output: config.json
`)
	writeFile(t, filepath.Join(root, ServicesDir, "ssserver", ExportsDir, "link", ManifestFilename), `
template: templates/share.txt.tmpl
defaults: element
output: share.txt
upstream:
  shared: {}
`)

	got, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(got.Exports) != 1 {
		t.Fatalf("Exports = %d, want 1", len(got.Exports))
	}
	if !got.Exports[0].Export.Upstream.Wants(UpstreamShared) {
		t.Fatalf("Upstream = %v, want it to want %q", got.Exports[0].Export.Upstream, UpstreamShared)
	}
}

// A service says once that one of its instances is the entrance for several
// routes; anything but the two values is a typo that would quietly reinstate
// the single-upstream rule.
func TestLoad_Downstreams(t *testing.T) {
	fansOut := func(t *testing.T, name, manifest string) bool {
		t.Helper()
		root := t.TempDir()
		writeFile(t, filepath.Join(root, ServicesDir, name, ManifestFilename), manifest)
		got, err := Load(root)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		for _, svc := range got.Services {
			if svc.Name == name {
				return svc.Manifest.FansOut()
			}
		}
		t.Fatalf("Load did not find service %q", name)
		return false
	}

	if !fansOut(t, "caddy", "auth: none\ndownstreams: many\ndefaults: document\ntemplate: t\noutput: Caddyfile\n") {
		t.Fatalf("FansOut = false, want true")
	}
	if fansOut(t, "plain", "auth: none\ntemplate: t\noutput: c\n") {
		t.Fatalf("FansOut = true for a service that declares nothing, want false")
	}

	// A value that is neither is recorded as a broken manifest rather than
	// read as "not many", which would quietly reinstate the single-upstream
	// rule on a service written to fan out.
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ServicesDir, "typo", ManifestFilename), "auth: none\ndownstreams: many-ish\ntemplate: t\noutput: c\n")
	got, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	for _, svc := range got.Services {
		if svc.Name != "typo" {
			continue
		}
		if !strings.Contains(problemMessage(got, svc.Dir, ManifestFilename), `downstreams "many-ish"`) {
			t.Fatalf("Broken = %q, want it to name the bad value", problemMessage(got, svc.Dir, ManifestFilename))
		}
	}
}

// TestLoad_DispatchWithoutFanOutIsBroken covers `dispatch` written on a
// service with one successor. It answers "which of this instance's several
// routes is this", so a service that has one route through each instance has
// nothing for it to tell apart, and writing it is a fan-out someone meant to
// declare and did not.
func TestLoad_DispatchWithoutFanOutIsBroken(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ServicesDir, "realm", ManifestFilename), `
auth: none
forwards: true
dispatch: port
template: templates/config.toml.tmpl
defaults: document
output: config.toml
`)

	got, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !strings.Contains(problemMessage(got, got.Services[0].Dir, ManifestFilename), "downstreams: many") {
		t.Fatalf("Broken = %q, want it to name the missing fan-out", problemMessage(got, got.Services[0].Dir, ManifestFilename))
	}
}

// TestLoad_ForwardsWithPerPrincipalAuthIsBroken covers a manifest saying two
// things that cannot both be true: a program that reads nothing it is given
// cannot authenticate anyone.
func TestLoad_ForwardsWithPerPrincipalAuthIsBroken(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ServicesDir, "realm", ManifestFilename), `
auth: per-principal
forwards: true
template: templates/config.toml.tmpl
defaults: document
output: config.toml
`)

	got, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !strings.Contains(problemMessage(got, got.Services[0].Dir, ManifestFilename), "authenticates nobody") {
		t.Fatalf("Broken = %q, want the contradiction named", problemMessage(got, got.Services[0].Dir, ManifestFilename))
	}
}

// TestLoad_DeploysFollowsTheContainerSection is what rule 24 reads: a service
// deploys containers when its deploy.yaml has a section for them, or will not
// load. One in the old form is refused, and says where its fields went.
func TestLoad_DeploysFollowsTheContainerSection(t *testing.T) {
	for _, tc := range []struct {
		name, file, text string
		deploys, loaded  bool
		problem          string
	}{
		{"none", "", "", false, false, ""},
		{"container", DeployFilename, "container: {defaults: {image: example:1}}\n", true, true, ""},
		{"host", DeployFilename, "host: {binary: {name: a, path: /a}, command: [/a]}\n", false, true, ""},
		{"broken", DeployFilename, "[", true, false, "parsing"},
		{"old", oldDockerFilename, "defaults: {image: example:1}\n", true, false, "no longer read; move it to deploy.yaml"},
		{"old beside new", oldDockerFilename, "defaults: {image: example:1}\n", true, true, "no longer read"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			svc := filepath.Join(root, ServicesDir, "app")
			writeFile(t, filepath.Join(svc, ManifestFilename), "defaults: document\ntemplate: t\noutput: server.env\n")
			if tc.name == "old beside new" {
				writeFile(t, filepath.Join(svc, DeployFilename), "host: {binary: {name: a, path: /a}, command: [/a]}\n")
			}
			if tc.file != "" {
				writeFile(t, filepath.Join(svc, tc.file), tc.text)
			}
			got, err := Load(root)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			s := got.Services[0]
			if s.Manifest.Deploys != tc.deploys || (s.Deployment != nil) != tc.loaded {
				t.Errorf("Deploys = %t, Deployment = %v", s.Manifest.Deploys, s.Deployment)
			}
			if problem := problemMessage(got, s.Dir, tc.file); (problem == "") != (tc.problem == "") || !strings.Contains(problem, tc.problem) {
				t.Errorf("problem = %q", problem)
			}
		})
	}
}

// TestLoad_ServiceWritingSeveralFiles: a program reading two files is one
// service. Samba's account table is not a second program — it is the other
// half of the same configuration, and a service of its own would put two
// halves of one truth behind two manifests.
func TestLoad_ServiceWritingSeveralFiles(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ServicesDir, "samba", ManifestFilename), `
auth: per-principal
defaults: document
files:
  - {template: templates/smb.conf.tmpl, output: smb.conf}
  - {template: templates/smbpasswd.tmpl, output: smbpasswd}
`)

	got, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.Services[0].Invalid {
		t.Fatalf("Broken = %q, want a service writing two files to load", problemMessage(got, got.Services[0].Dir, ManifestFilename))
	}
	renders := got.Services[0].Manifest.Renders()
	if len(renders) != 2 {
		t.Fatalf("Renders() returned %d files, want 2", len(renders))
	}
	if renders[0].Output != "smb.conf" || renders[1].Output != "smbpasswd" {
		t.Fatalf("Renders() = %v, want the declared order", renders)
	}
}

// TestLoad_OneFileServiceRendersThroughTheSameList: the one-file form is
// the same declaration written shorter, so nothing downstream has to ask
// which of the two a manifest used.
func TestLoad_OneFileServiceRendersThroughTheSameList(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ServicesDir, "microbin", ManifestFilename), "defaults: document\ntemplate: t.tmpl\noutput: server.env\n")

	got, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	renders := got.Services[0].Manifest.Renders()
	if len(renders) != 1 || renders[0].Template != "t.tmpl" || renders[0].Output != "server.env" {
		t.Fatalf("Renders() = %v, want the one declared file", renders)
	}
}

// TestLoad_ServiceWritingBothFormsIsBroken: files and template say the same
// thing, so a manifest writing both leaves which one renders up to whoever
// reads the code.
func TestLoad_ServiceWritingBothFormsIsBroken(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ServicesDir, "samba", ManifestFilename), `
template: templates/smb.conf.tmpl
output: smb.conf
files:
  - {template: templates/smbpasswd.tmpl, output: smbpasswd}
`)

	got, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !strings.Contains(problemMessage(got, got.Services[0].Dir, ManifestFilename), "files") {
		t.Fatalf("Broken = %q, want it to name the two forms", problemMessage(got, got.Services[0].Dir, ManifestFilename))
	}
}

// TestLoad_ServiceWritingOneOutputTwiceIsBroken: the second file would
// overwrite the first in a folder and duplicate an entry in a zip, and
// which survived would depend on the writer.
func TestLoad_ServiceWritingOneOutputTwiceIsBroken(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ServicesDir, "samba", ManifestFilename), `
defaults: document
files:
  - {template: a.tmpl, output: smb.conf}
  - {template: b.tmpl, output: smb.conf}
`)

	got, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !strings.Contains(problemMessage(got, got.Services[0].Dir, ManifestFilename), "smb.conf") {
		t.Fatalf("Broken = %q, want it to name the output written twice", problemMessage(got, got.Services[0].Dir, ManifestFilename))
	}
}

// TestLoad_AccountsByPersonIsRead: the one value besides the default loads,
// and says what the account is called.
func TestLoad_AccountsByPersonIsRead(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ServicesDir, "samba", ManifestFilename),
		"auth: per-principal\naccounts: person\ndefaults: document\ntemplate: t\noutput: smb.conf\n")

	got, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.Services[0].Invalid {
		t.Fatalf("Broken = %q", problemMessage(got, got.Services[0].Dir, ManifestFilename))
	}
	if !got.Services[0].Manifest.NamesAccountsByPerson() {
		t.Fatal("NamesAccountsByPerson() = false, want true")
	}
}

// TestLoad_UnknownAccountsIsBroken: a misspelling would otherwise read as
// the default and give accounts a suffix nobody expected.
func TestLoad_UnknownAccountsIsBroken(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ServicesDir, "samba", ManifestFilename),
		"auth: per-principal\naccounts: people\ntemplate: t\noutput: smb.conf\n")

	got, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !strings.Contains(problemMessage(got, got.Services[0].Dir, ManifestFilename), "people") {
		t.Fatalf("Broken = %q, want it to name the value", problemMessage(got, got.Services[0].Dir, ManifestFilename))
	}
}

// TestLoad_AccountsWithoutAnAccountTableIsBroken: a service authenticating
// nobody has no account to name.
func TestLoad_AccountsWithoutAnAccountTableIsBroken(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ServicesDir, "microbin", ManifestFilename),
		"auth: none\naccounts: person\ntemplate: t\noutput: server.env\n")

	got, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !strings.Contains(problemMessage(got, got.Services[0].Dir, ManifestFilename), "accounts") {
		t.Fatalf("Broken = %q, want it to say there is no account to name", problemMessage(got, got.Services[0].Dir, ManifestFilename))
	}
}

func TestLoad_LinkIsRead(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ServicesDir, "relay", ManifestFilename), `
auth: none
forwards: true
link:
  from:
    values: {}
  to:
    auth: per-principal
    values: {optional: true}
`)
	got, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	s := got.Services[0]
	if s.Invalid {
		t.Fatalf("Broken = %q", problemMessage(got, s.Dir, ManifestFilename))
	}
	m := s.Manifest
	if !m.LinkFrom() || !m.LinkTo() || !m.Link.From.Wants(UpstreamValues) || m.Link.To.Auth != AuthPerPrincipal || !m.Link.To.Wants[UpstreamValues].Optional {
		t.Fatalf("Link = %+v", m.Link)
	}
}

func TestLoad_NoLinkIsNeitherEnd(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ServicesDir, "ss", ManifestFilename), "auth: per-principal\n")
	got, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if m := got.Services[0].Manifest; m.LinkFrom() || m.LinkTo() {
		t.Fatalf("Link = %+v, want neither end", m.Link)
	}
}

func TestLoad_BrokenLink(t *testing.T) {
	for name, link := range map[string]string{
		"unknown key":           "link:\n  via: x\n",
		"unknown from":          "link:\n  from:\n    secret: {}\n",
		"unknown to key":        "link:\n  to:\n    shared: {}\n",
		"unknown to values key": "link:\n  to:\n    values: {unknown: true}\n",
		"unknown to auth":       "link:\n  to:\n    auth: maybe\n",
		"empty link":            "link: {}\n",
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, filepath.Join(root, ServicesDir, "x", ManifestFilename), "auth: none\n"+link)
			got, err := Load(root)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if !got.Services[0].Invalid {
				t.Fatal("Broken = empty, want an error")
			}
		})
	}
}

// problemMessage returns the diagnostic for the named manifest file.
func problemMessage(root *Root, path ...string) string {
	file := filepath.Join(path...)
	for _, p := range root.Problems {
		if p.File == file {
			return p.Message
		}
	}
	return ""
}

// TestLoad_DefaultsKind: a missing or unknown defaults kind only fails at
// render time otherwise, so check would pass a root that export refuses. A
// service that renders nothing may leave the kind out; one it writes is
// still checked. Each file is named in want, empty when it must load.
func TestLoad_DefaultsKind(t *testing.T) {
	const (
		service = "auth: none\n"
		renders = "template: t\noutput: app.conf\n"
		export  = "template: t\noutput: client.conf\n"
	)
	for _, tc := range []struct {
		name, defaults, body string
		extras, broken       bool
	}{
		{"missing", "", renders, true, true},
		{"unknown", "defaults: overlay\n", renders, true, true},
		{"rendering nothing, omitted", "", "", false, false},
		{"rendering nothing, unknown", "defaults: overlay\n", "", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, ServicesDir, "app")
			files := [][]string{{ManifestFilename}}
			writeFile(t, filepath.Join(dir, ManifestFilename), service+tc.defaults+tc.body)
			if tc.extras {
				writeFile(t, filepath.Join(dir, ExportsDir, "client", ManifestFilename), tc.defaults+export)
				files = append(files, []string{ExportsDir, "client", ManifestFilename})
			}
			got, err := Load(root)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			for _, parts := range files {
				msg := problemMessage(got, append([]string{got.Services[0].Dir}, parts...)...)
				if tc.broken != strings.Contains(msg, "defaults") || (!tc.broken && msg != "") {
					t.Errorf("%s problem = %q, broken %t", filepath.Join(parts...), msg, tc.broken)
				}
			}
		})
	}
}
