package deploy

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const assetDefinition = `binary:
  name: example-client
  path: /bin/sh
command: ["/bin/sh"]
assets:
  - github: example-org/dashboard
    version: latest
    name: dashboard.tar.gz
    destination: etc/dashboard
    overlay:
      config.js: config.json
    required: [index.html, config.js]
`

func assetArchive(t *testing.T, files ...string) []byte {
	t.Helper()
	var data bytes.Buffer
	gz := gzip.NewWriter(&data)
	tarball := tar.NewWriter(gz)
	for _, name := range files {
		if err := tarball.WriteHeader(&tar.Header{Name: name, Mode: 0755, Size: int64(len(name))}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(tarball, name); err != nil {
			t.Fatal(err)
		}
	}
	if err := tarball.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

type releaseFixture struct {
	archive           []byte
	tag, digest, name string
	repo              string
	lookups           int
}

func (f *releaseFixture) RoundTrip(req *http.Request) (*http.Response, error) {
	var payload []byte
	repo := f.repo
	if repo == "" {
		repo = "example-org/dashboard"
	}
	switch req.URL.Host {
	case "api.github.com":
		f.lookups++
		if req.URL.Path != "/repos/"+repo+"/releases/latest" &&
			req.URL.Path != "/repos/"+repo+"/releases/tags/"+f.tag {
			return nil, fmt.Errorf("unexpected release URL %s", req.URL)
		}
		payload, _ = json.Marshal(githubRelease{Tag: f.tag, Assets: []githubAsset{
			{Name: f.name, ID: 42, Digest: f.digest, URL: "https://github.com/" + repo + "/releases/download/" + f.tag + "/" + f.name},
		}})
	case "github.com":
		payload = f.archive
	default:
		return nil, fmt.Errorf("unexpected asset URL %s", req.URL)
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(payload))}, nil
}

func (f *releaseFixture) resolver() *releaseResolver {
	r := newReleaseResolver()
	r.client.Transport = f
	return r
}

func (f *releaseFixture) setArchive(data []byte) {
	f.archive = data
	f.digest = fmt.Sprintf("sha256:%x", sha256.Sum256(data))
}

func assetBuildInput(t *testing.T) (string, string, Options) {
	t.Helper()
	src, defs := writeExport(t), t.TempDir()
	installed := filepath.Join(t.TempDir(), "installed")
	m := filepath.Join(src, "manifest.yaml")
	writeGoldenInput(t, m, []byte(readString(t, m)+"dir: "+installed+"\n"), 0600)
	writeGoldenInput(t, filepath.Join(defs, "example-client.yaml"), []byte(assetDefinition), 0600)
	return defined(t, src, defs), installed, Options{Platform: "darwin/arm64"}
}

func TestReleaseAssetsBuildAndInstall(t *testing.T) {
	src, installed, opt := assetBuildInput(t)
	root := t.TempDir()
	old, newer := filepath.Join(root, "old"), filepath.Join(root, "new")
	f := &releaseFixture{tag: "v1", name: "dashboard.tar.gz"}
	f.setArchive(assetArchive(t, "index.html", "old.css", "config.js"))
	first, err := buildAll([]BuildTarget{{src, old}, {src, newer}}, opt, f.resolver())
	if err != nil || f.lookups != 1 || first[0].Assets[0].Tag != "v1" {
		t.Fatalf("first build: %v, %v", first, err)
	}
	f.tag = "v2"
	f.setArchive(assetArchive(t, "index.html", "new.css"))
	second, err := buildAll([]BuildTarget{{src, newer}}, opt, f.resolver())
	if err != nil || second[0].Assets[0].Tag != "v2" {
		t.Fatalf("second build: %v, %v", second, err)
	}
	if got := readString(t, filepath.Join(old, "mnt", "etc/dashboard/config.js")); got != readString(t, filepath.Join(src, "config.json")) {
		t.Fatalf("overlay: %q", got)
	}
	custom := filepath.Join(installed, "mnt/etc/dashboard/local.css")
	for _, b := range []string{old, installed, newer, old} {
		out, err := ctlRun(t, b, nil, "install", "--yes")
		if err != nil {
			t.Fatalf("install %s: %v\n%s", b, err, out)
		}
		// Also where the temporary directory is reached through a link.
		if strings.Contains(out, "may be deleted") == (b == installed) {
			t.Errorf("install %s says of its bundle:\n%s", b, out)
		}
		if b == old {
			writeGoldenInput(t, custom, []byte("local"), 0600)
			if err := os.MkdirAll(filepath.Join(installed, "mnt", "var"), 0700); err != nil {
				t.Fatal(err)
			}
			writeGoldenInput(t, filepath.Join(installed, "mnt", "var/state"), []byte("state"), 0600)
		}
		if b == newer {
			if readString(t, custom) != "local" {
				t.Fatal("unmanaged asset removed")
			}
			if _, err := os.Stat(filepath.Join(installed, "mnt", "etc/dashboard/old.css")); !os.IsNotExist(err) {
				t.Fatalf("old asset remains: %v", err)
			}
			if got := readString(t, filepath.Join(installed, "mnt", "var/state")); got != "state" {
				t.Fatal("state changed")
			}
		}
	}
	receipt := readString(t, filepath.Join(installed, assetMetadataDir, "assets.yaml"))
	if !strings.Contains(receipt, "tag: v1") {
		t.Fatalf("rollback receipt: %s", receipt)
	}
}

func TestReleaseAssetBuildWithDeferredBinary(t *testing.T) {
	src, _, opt := assetBuildInput(t)
	f := &releaseFixture{tag: "v1", name: "dashboard.tar.gz"}
	f.setArchive(assetArchive(t, "index.html"))
	def := strings.Replace(assetDefinition, "    version: latest", "    version: '1'", 1)
	def = strings.Replace(def, "  path: /bin/sh", `  release:
    github: example-org/dashboard
    version: latest
    url: "binary-{target}"
    targets: {darwin/arm64: mac-arm64}`, 1)
	redefine(t, src, def)
	dst := filepath.Join(t.TempDir(), "bundle")
	opt.Download = DownloadInstall
	results, err := buildAll([]BuildTarget{{src, dst}}, opt, f.resolver())
	if err != nil || len(results) != 1 || results[0].Assets[0].Tag != f.tag || f.lookups != 1 {
		t.Fatalf("fixed asset and deferred binary: %v, %v", results, err)
	}
	if _, err := os.Stat(filepath.Join(dst, "mnt/bin/example-client")); !os.IsNotExist(err) {
		t.Fatalf("bundle should defer the main executable: %v", err)
	}
}

func TestReleaseAssetBuildFailuresPreserveBundle(t *testing.T) {
	src, _, opt := assetBuildInput(t)
	dst := filepath.Join(t.TempDir(), "existing")
	f := &releaseFixture{tag: "v1", name: "dashboard.tar.gz"}
	f.setArchive(assetArchive(t, "index.html"))
	if _, err := buildAll([]BuildTarget{{src, dst}}, opt, f.resolver()); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(dst, assetChecksums)
	previous := readString(t, index)
	for _, tc := range []struct{ name, asset, digest, file, want string }{
		{"missing asset", "other.tar.gz", "", "index.html", "no asset"},
		{"missing digest", "dashboard.tar.gz", "none", "index.html", "no valid"},
		{"wrong digest", "dashboard.tar.gz", "sha256:" + strings.Repeat("0", 64), "index.html", "mismatch"},
		{"traversal", "dashboard.tar.gz", "", "../index.html", "leaves"},
		{"required", "dashboard.tar.gz", "", "other.html", "required regular file"},
		{"required case", "dashboard.tar.gz", "", "Index.html", "required regular file"},
		{"case alias", "dashboard.tar.gz", "", "INDEX.HTML", "paths conflict"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.name = tc.asset
			files := []string{tc.file}
			if tc.name == "case alias" {
				files = append(files, "index.html")
			}
			f.setArchive(assetArchive(t, files...))
			if tc.digest != "" {
				f.digest = tc.digest
			}
			if _, err := buildAll([]BuildTarget{{src, dst}}, opt, f.resolver()); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("build error: %v", err)
			}
			if readString(t, index) != previous {
				t.Fatal("previous bundle changed")
			}
		})
	}
	f.name = "dashboard.tar.gz"
	f.setArchive(assetArchive(t, "index.html", "addition.css"))
	bad := t.TempDir()
	if _, err := buildAll([]BuildTarget{{src, dst}, {bad, filepath.Join(t.TempDir(), "next")}}, opt, f.resolver()); err == nil {
		t.Fatal("invalid batch succeeded")
	}
	if readString(t, index) != previous {
		t.Fatal("batch published its first target")
	}
}

func TestReleaseAssetPreflightBeforeServiceChanges(t *testing.T) {
	src, installed, opt := assetBuildInput(t)
	f := &releaseFixture{tag: "v1", name: "dashboard.tar.gz"}
	f.setArchive(assetArchive(t, "index.html"))
	opt.Platform = "linux/amd64"
	dst := filepath.Join(t.TempDir(), "incoming")
	if _, err := buildAll([]BuildTarget{{src, dst}}, opt, f.resolver()); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(installed, "mnt/config.json")
	if err := os.MkdirAll(filepath.Dir(old), 0700); err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, filepath.Join(installed, HostManagedFile), []byte("mnt/config.json\n"), 0600)
	writeGoldenInput(t, old, []byte("old configuration"), 0600)
	ctl := filepath.Join(dst, "ctl")
	script := strings.NewReplacer(systemdRun, t.TempDir(), "$(uname -m)", "x86_64").Replace(readString(t, ctl))
	script = strings.Replace(script, "set -eu", "set -eu\nstat() { printf '%s\\n' owner; }\ngetent() { echo 'owner:x:0:0::/tmp:/bin/sh'; }\n"+digestShell, 1)
	script = strings.Replace(script, "case \"${1:-}\" in", "as_root() { :; }\nfind() { if [ \"$1\" != \"$HERE\" ]; then command find \"$@\"; fi; }\nprepare_binary() { echo unexpected-prepare; exit 91; }\nsystemctl() { echo unexpected-systemctl; exit 92; }\ncase \"${1:-}\" in", 1)
	writeGoldenInput(t, ctl, []byte(script), 0755)
	asset := filepath.Join(dst, "mnt", "etc/dashboard/index.html")
	for _, change := range []func() error{
		func() error { return os.WriteFile(asset, []byte("changed"), 0600) },
		func() error { return os.Remove(asset) },
	} {
		if err := change(); err != nil {
			t.Fatal(err)
		}
		out, err := ctlRun(t, dst, nil, "install", "--yes")
		if err == nil || !strings.Contains(out, "Invalid bundle configuration") || strings.Contains(out, "unexpected-") {
			t.Fatalf("preflight: %v\n%s", err, out)
		}
		if readString(t, old) != "old configuration" {
			t.Fatal("preflight changed the installed config")
		}
	}
}

func TestReleaseAssetAcceptsTgz(t *testing.T) {
	a := ReleaseAsset{GitHub: "example-org/dashboard", Version: "1", Name: "dashboard.tgz", Destination: "etc/dashboard"}
	if err := a.Check(); err != nil {
		t.Fatalf("check: %v", err)
	}
	a.Name = "dashboard.zip"
	if err := a.Check(); err == nil {
		t.Fatal("a .zip passed the check")
	}
}

func TestAssetInstallRefusesMissingCarriedBinary(t *testing.T) {
	src, installed, opt := assetBuildInput(t)
	f := &releaseFixture{tag: "v1", name: "dashboard.tar.gz"}
	f.setArchive(assetArchive(t, "index.html"))
	opt.Binary = filepath.Join(t.TempDir(), "program")
	writeGoldenInput(t, opt.Binary, []byte("#!/bin/sh\nexit 0\n"), 0755)
	dst := filepath.Join(t.TempDir(), "bundle")
	if _, err := buildAll([]BuildTarget{{src, dst}}, opt, f.resolver()); err != nil {
		t.Fatal(err)
	}
	if out, err := ctlRun(t, dst, nil, "install", "--yes"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if err := os.Remove(filepath.Join(dst, "mnt/bin/example-client")); err != nil {
		t.Fatal(err)
	}
	out, err := ctlRun(t, dst, nil, "install", "--yes")
	if err == nil || !strings.Contains(out, "invalid carried executable") {
		t.Fatalf("%v: %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(installed, "mnt/bin/example-client")); err != nil {
		t.Fatal(err)
	}
}

func TestHostAssetDestinationRemainsUnderEtc(t *testing.T) {
	src, _, opt := assetBuildInput(t)
	redefine(t, src, strings.Replace(assetDefinition, "destination: etc/dashboard", "destination: dashboard", 1))
	if _, err := buildAll([]BuildTarget{{src, filepath.Join(t.TempDir(), "bundle")}}, opt, (&releaseFixture{}).resolver()); err == nil || !strings.Contains(err.Error(), "below etc/") {
		t.Fatalf("host asset destination: %v", err)
	}
}

// An archive outside GitHub is what its digest says, whoever serves it.
func TestAssetOfAnyAddress(t *testing.T) {
	archive := assetArchive(t, "index.html")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(archive) }))
	defer server.Close()
	asset := ReleaseAsset{URL: server.URL + "/files/site.tar.gz?token=hidden", SHA256: fmt.Sprintf("%X", sha256.Sum256(archive)), Destination: "etc/site", Required: []string{"index.html"}}
	if err := asset.Check(); err != nil || asset.ArchiveName() != "site.tar.gz" {
		t.Fatal(err, asset.ArchiveName())
	}
	stage := t.TempDir()
	got, err := stageAssets([]ReleaseAsset{asset}, stage, newReleaseResolver(), nil)
	if err != nil || len(got) != 1 || got[0].Reference(true) != server.URL+"/files/site.tar.gz" || strings.Contains(fmt.Sprint(got), "hidden") || !exists(filepath.Join(stage, "etc/site/index.html")) {
		t.Fatalf("%v, %+v", err, got)
	}
	asset.SHA256 = strings.Repeat("0", 64)
	if _, err := stageAssets([]ReleaseAsset{asset}, t.TempDir(), newReleaseResolver(), nil); err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Errorf("another archive: %v", err)
	}
	server.Close()
	for _, address := range []string{asset.URL, "https://example.invalid/a.tgz?token=hidden"} {
		asset.URL = address
		if _, err := stageAssets([]ReleaseAsset{asset}, t.TempDir(), newReleaseResolver(), nil); err == nil || strings.Contains(err.Error(), "hidden") {
			t.Errorf("a server that does not answer: %v", err)
		}
	}
}

// Whatever goes wrong with a download, its address is told without what may be secret.
func TestReceiveDownload_TellsNoSecret(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	address := strings.Replace(server.URL, "http://", "http://alice:hidden@", 1) + "/app?token=hidden"
	missing := receiveDownload(http.DefaultClient, address, io.Discard, 0)
	server.Close()
	down := receiveDownload(http.DefaultClient, address, io.Discard, 0)
	for name, err := range map[string]error{"404": missing, "refused": down} {
		if err == nil || strings.Contains(err.Error(), "hidden") || !strings.Contains(err.Error(), server.URL+"/app: ") || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
