package deploy

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"debug/elf"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
)

func TestGoSourceBundle(t *testing.T) {
	tool, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOPROXY", "file://"+goTestProxy(t))
	t.Setenv("GOSUMDB", "off")
	cache := t.TempDir()
	t.Setenv("GOMODCACHE", cache)
	t.Cleanup(func() {
		extracted := filepath.Join(cache, "example.test", "tool@v1.0.0")
		if err := os.Chmod(extracted, 0o700); err != nil && !os.IsNotExist(err) {
			t.Error(err)
		}
	})
	goEnv := filepath.Join(t.TempDir(), "goenv")
	personalBin := filepath.Join(t.TempDir(), "bin")
	writeGoldenInput(t, goEnv, []byte("GOBIN="+personalBin+"\nGOFLAGS=-tags=example\n"), 0o600)
	t.Setenv("GOENV", goEnv)
	t.Setenv("GOBIN", "")
	src, defs, root := writeExport(t), t.TempDir(), t.TempDir()
	dst := filepath.Join(root, "bundle")
	manifest := filepath.Join(src, bundle.ManifestFile)
	writeGoldenInput(t, manifest, []byte(readString(t, manifest)+"platform: linux/amd64\n"), 0o600)
	def := filepath.Join(defs, "example-client.yaml")
	const definition = "binary:\n  name: example-client\n  go: {package: example.test/tool, version: v1.0.0}\ncommand: ['{bin}/example-client']\n"
	writeGoldenInput(t, def, []byte(definition), 0o600)
	opt := Options{GoToolchain: tool}
	m, err := bundle.Read(installedIn(t, defined(t, src, defs), "/srv/rhumb"))
	if err != nil {
		t.Fatal(err)
	}
	if got := Describe(m, opt); got.Err == nil || !strings.Contains(got.Err.Error(), "--download build") {
		t.Fatalf("default mode: %+v", got)
	}
	opt.Download = DownloadBuild
	if err := Build(defined(t, src, defs), dst, opt); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(personalBin); !os.IsNotExist(err) {
		t.Fatalf("wrote to user bin: %v", err)
	}
	compressed, err := os.ReadFile(filepath.Join(dst, "mnt", "bin", "example-client.gz"))
	if err != nil {
		t.Fatal(err)
	}
	reader, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		t.Fatal(err)
	}
	var binary bytes.Buffer
	if _, err := binary.ReadFrom(reader); err != nil {
		t.Fatal(err)
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	executable, err := elf.NewFile(bytes.NewReader(binary.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	defer executable.Close()
	if executable.Machine != elf.EM_X86_64 {
		t.Fatalf("wrong architecture: %s", executable.Machine)
	}
	helper := filepath.Join(defs, "example-client", "example-client")
	if err := os.MkdirAll(filepath.Dir(helper), 0o700); err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, helper, []byte("old program"), 0o755)
	if err := Build(defined(t, src, defs), dst, opt); err == nil || !strings.Contains(err.Error(), "has the name of a program the bundle holds") {
		t.Fatalf("collision: %v", err)
	}
	if err := os.Remove(helper); err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, def, []byte(strings.Replace(definition, "v1.0.0", "v1.1.0", 1)), 0o600)
	if err := Build(defined(t, src, defs), dst, opt); err == nil {
		t.Fatal("accepted missing version")
	}
	remaining, err := os.ReadFile(filepath.Join(dst, "mnt", "bin", "example-client.gz"))
	if err != nil || !bytes.Equal(remaining, compressed) {
		t.Fatalf("failed build changed the bundle: %v", err)
	}
}

func goTestProxy(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	versions := filepath.Join(root, "example.test/tool/@v")
	if err := os.MkdirAll(versions, 0o700); err != nil {
		t.Fatal(err)
	}
	const mod = "module example.test/tool\n\ngo 1.20\n"
	writeGoldenInput(t, filepath.Join(versions, "v1.0.0.mod"), []byte(mod), 0o600)
	writeGoldenInput(t, filepath.Join(versions, "v1.0.0.info"), []byte(`{"Version":"v1.0.0","Time":"2020-01-01T00:00:00Z"}`), 0o600)
	writeGoldenInput(t, filepath.Join(versions, "list"), []byte("v1.0.0\n"), 0o600)
	var payload bytes.Buffer
	zipFile := zip.NewWriter(&payload)
	for name, content := range map[string]string{"go.mod": mod, "main.go": "package main\nfunc main() {}\n"} {
		file, err := zipFile.Create("example.test/tool@v1.0.0/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zipFile.Close(); err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, filepath.Join(versions, "v1.0.0.zip"), payload.Bytes(), 0o600)
	return root
}
