package deploy

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
)

func containerAssetInput(t *testing.T, installed string) string {
	t.Helper()
	src := t.TempDir()
	writeGoldenInput(t, filepath.Join(src, "settings.json"), []byte("{\"example\":true}"), 0600)
	writeGoldenInput(t, filepath.Join(src, bundle.ManifestFile), []byte(`schema: 1
node: node-1
instance: example-01
service: example
runtime: docker
files:
  - {path: settings.json, place: settings.json, mode: "0644"}
container:
  dir: `+installed+`
  name: example-01
  hostname: example-01
  image: example:1
  assets:
    - github: example-org/project
      version: latest
      name: resources.tar.gz
      destination: resources
      overlay: {settings.json: settings.json}
      required: [index.html, settings.json]
  mounts:
    - {source: `+installed+`/mnt/resources, target: /app/resources, ro: true, create: true}
`), 0600)
	return src
}

func TestContainerAssetsInstallAndRecreate(t *testing.T) {
	installed := filepath.Join(t.TempDir(), "installed")
	src := containerAssetInput(t, installed)
	f := &releaseFixture{tag: "v1", name: "resources.tar.gz", repo: "example-org/project"}
	f.setArchive(assetArchive(t, "index.html", "old.css"))
	build := func(opt Options) string {
		t.Helper()
		dst := filepath.Join(t.TempDir(), "bundle")
		if _, err := buildAll([]BuildTarget{{src, dst}}, opt, f.resolver()); err != nil {
			t.Fatal(err)
		}
		return dst
	}
	old := build(Options{})
	same := build(Options{})
	compose := func(dir string) string { return readString(t, filepath.Join(dir, "compose.yaml")) }
	if compose(old) != compose(same) || !strings.Contains(compose(old), "org.rhumb.assets:") || !strings.Contains(compose(old), "read_only: true") {
		t.Fatal("asset identity or mount is missing or unstable")
	}
	f.tag = "v2"
	version := build(Options{})
	if compose(version) == compose(old) {
		t.Fatal("release version did not change compose")
	}
	f.setArchive(assetArchive(t, "index.html", "new.css"))
	newer := build(Options{})
	if compose(newer) == compose(version) {
		t.Fatal("release digest did not change compose")
	}
	env := []string{"COMPOSE=" + fakeCompose(t, installed), "PATH=" + fakeDocker(t) + ":" + os.Getenv("PATH")}
	for _, dst := range []string{old, newer} {
		if out, err := ctlRun(t, dst, env, "install", "--accept-external-storage"); err != nil {
			t.Fatalf("install: %v\n%s", err, out)
		}
	}
	if _, err := os.Stat(filepath.Join(installed, "mnt/resources/old.css")); !os.IsNotExist(err) {
		t.Fatal("stale asset was not removed")
	}
	if got := readString(t, filepath.Join(installed, "mnt/resources/settings.json")); got != readString(t, filepath.Join(src, "settings.json")) {
		t.Fatal("overlay differs")
	}
	writeGoldenInput(t, filepath.Join(newer, "files/resources/index.html"), []byte("tampered"), 0600)
	before := readString(t, filepath.Join(installed, "mnt/resources/index.html"))
	if out, err := ctlRun(t, newer, env, "install", "--accept-external-storage"); err == nil || !strings.Contains(out, "Invalid bundle configuration") {
		t.Fatalf("invalid install: %v\n%s", err, out)
	}
	if readString(t, filepath.Join(installed, "mnt/resources/index.html")) != before {
		t.Fatal("failed preflight changed install")
	}
}

func TestLocalAssetOverrideBothRuntimes(t *testing.T) {
	host, _, hostOpt := assetBuildInput(t)
	container := containerAssetInput(t, filepath.Join(t.TempDir(), "installed"))
	archive := assetArchive(t, "index.html")
	local := filepath.Join(t.TempDir(), "archive.tar.gz")
	writeGoldenInput(t, local, archive, 0600)
	for _, tc := range []struct {
		src, name string
		opt       Options
	}{{host, "dashboard.tar.gz", hostOpt}, {container, "resources.tar.gz", Options{}}} {
		t.Run(tc.name, func(t *testing.T) {
			dst := filepath.Join(t.TempDir(), "bundle")
			tc.opt.Assets = []string{tc.name + "=" + local}
			f := &releaseFixture{}
			results, err := buildAll([]BuildTarget{{tc.src, dst}}, tc.opt, f.resolver())
			if err != nil {
				t.Fatal(err)
			}
			got := results[0].Assets[0]
			if f.lookups != 0 || got.Source != AssetSourceLocal || got.Digest != fmt.Sprintf("sha256:%x", sha256.Sum256(archive)) {
				t.Fatalf("bad local receipt: %+v", got)
			}
			tc.opt.Assets = append(tc.opt.Assets, "missing.tar.gz="+local)
			if _, err := buildAll([]BuildTarget{{tc.src, dst}}, tc.opt, f.resolver()); err == nil || !strings.Contains(err.Error(), "names no declared asset") {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestContainerAssetOverlayChangesIdentityAndProtectsControlFiles(t *testing.T) {
	installed := filepath.Join(t.TempDir(), "installed")
	src := containerAssetInput(t, installed)
	f := &releaseFixture{tag: "v1", name: "resources.tar.gz", repo: "example-org/project"}
	f.setArchive(assetArchive(t, "index.html"))
	build := func() string {
		t.Helper()
		dst := filepath.Join(t.TempDir(), "bundle")
		if _, err := buildAll([]BuildTarget{{src, dst}}, Options{}, f.resolver()); err != nil {
			t.Fatal(err)
		}
		return dst
	}
	original := build()
	writeGoldenInput(t, filepath.Join(src, "settings.json"), []byte(`{"example":false}`), 0600)
	updated := build()
	if readString(t, filepath.Join(original, "compose.yaml")) == readString(t, filepath.Join(updated, "compose.yaml")) {
		t.Fatal("changed overlay did not change the asset identity")
	}
	env := []string{"COMPOSE=" + fakeCompose(t, installed), "PATH=" + fakeDocker(t) + ":" + os.Getenv("PATH")}
	if out, err := ctlRun(t, original, env, "install", "--accept-external-storage"); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	for _, name := range []string{"compose.yaml", bundle.ManifestFile} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(updated, name)
			prior := readString(t, path)
			writeGoldenInput(t, path, []byte(prior+"\n# tampered\n"), 0600)
			if out, err := ctlRun(t, updated, env, "install", "--accept-external-storage"); err == nil || !strings.Contains(out, "Invalid bundle configuration") {
				t.Fatalf("tampered control accepted: %v\n%s", err, out)
			}
			writeGoldenInput(t, path, []byte(prior), 0600)
			if got := readString(t, filepath.Join(installed, "mnt/resources/settings.json")); got != `{"example":true}` {
				t.Fatal("failed control verification changed asset")
			}
		})
	}
}

func TestContainerAssetFileToDirectoryWithCheck(t *testing.T) {
	installed := filepath.Join(t.TempDir(), "installed")
	src := containerAssetInput(t, installed)
	manifest := filepath.Join(src, bundle.ManifestFile)
	writeGoldenInput(t, manifest, []byte(readString(t, manifest)+"  check: [example, check]\n"), 0600)
	f := &releaseFixture{tag: "v1", name: "resources.tar.gz", repo: "example-org/project"}
	env := []string{"COMPOSE=" + fakeCompose(t, installed), "PATH=" + fakeDocker(t) + ":" + os.Getenv("PATH")}
	for _, name := range []string{"item", "item/child"} {
		f.setArchive(assetArchive(t, "index.html", name))
		dst := filepath.Join(t.TempDir(), "bundle")
		if _, err := buildAll([]BuildTarget{{src, dst}}, Options{}, f.resolver()); err != nil {
			t.Fatal(err)
		}
		if out, err := ctlRun(t, dst, env, "install", "--accept-external-storage"); err != nil {
			t.Fatalf("install %s: %v\n%s", name, err, out)
		}
		if got := readString(t, filepath.Join(installed, "mnt/resources", name)); got != name {
			t.Fatalf("installed %q", got)
		}
	}
	if !strings.Contains(readString(t, filepath.Join(installed, "calls")), "run --rm") {
		t.Fatal("configuration check did not run")
	}
}

func TestLocalAssetDigestPinnedAcrossBatch(t *testing.T) {
	local := filepath.Join(t.TempDir(), "archive.tar.gz")
	writeGoldenInput(t, local, assetArchive(t, "first"), 0600)
	override := &assetOverride{path: local}
	a := ReleaseAsset{Name: "example.tar.gz", Destination: "etc/example"}
	r := (&releaseFixture{}).resolver()
	if _, err := stageAsset(a, t.TempDir(), r, override); err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, local, assetArchive(t, "second"), 0600)
	if _, err := stageAsset(a, t.TempDir(), r, override); err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("changed local archive: %v", err)
	}
}

func TestContainerAssetRejectsMaskedMount(t *testing.T) {
	src := containerAssetInput(t, filepath.Join(t.TempDir(), "installed"))
	m, err := bundle.Read(src)
	if err != nil {
		t.Fatal(err)
	}
	m.Container.Volumes = map[string]string{"example-data": "/app/resources/state"}
	if err := m.CheckContainerAssets(); err == nil || !strings.Contains(err.Error(), "masked") {
		t.Fatalf("masked mount: %v", err)
	}
	m.Container.Volumes["example-data"] = "/app"
	if err := m.CheckContainerAssets(); err != nil {
		t.Fatalf("parent mount: %v", err)
	}
}

func TestContainerAssetCannotClaimMetadata(t *testing.T) {
	src := containerAssetInput(t, filepath.Join(t.TempDir(), "installed"))
	m, err := bundle.Read(src)
	if err != nil {
		t.Fatal(err)
	}
	m.Container.Assets[0].Destination = ".rhumb-release"
	m.Container.Mounts[0].Source = filepath.Join(m.Container.Dir, bundle.RuntimePath(".rhumb-release"))
	if err := m.CheckContainerAssets(); err == nil {
		t.Fatal("asset claimed bundle metadata")
	}
}
