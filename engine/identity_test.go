package engine

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/d0u9/rhumb/internal/golden"
)

func TestCallerIdentityRender(t *testing.T) {
	root := "../derive/testdata/caller-identity"
	r, _ := identityRenderer(t, root)
	paths := ImpliedSecrets(r.Data.Derived)
	want := []string{"host-b/gate-01/web/alice/default", "host-b/proxy-01/self/example-key"}
	var got []string
	for _, p := range paths {
		got = append(got, filepath.ToSlash(p.String()))
	}
	if !slices.Equal(got, want) {
		t.Fatalf("implied secrets = %v, want %v", got, want)
	}

	proxy := identityArtefact(t, r, "host-b/proxy-01")
	web := identityArtefact(t, r, "host-b/web-01")
	legacy := t.TempDir()
	if err := os.CopyFS(legacy, os.DirFS(root)); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(legacy, "services", "example-proxy", "confgen.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Replace(data, []byte("identity: caller\n"), nil, 1), 0o600); err != nil {
		t.Fatal(err)
	}
	old, _ := identityRenderer(t, legacy)
	if !bytes.Equal(proxy, identityArtefact(t, old, "host-b/proxy-01")) {
		t.Fatal("caller identity changed proxy dispatch or self rendering")
	}
	if !bytes.Equal(web, identityArtefact(t, old, "host-b/web-01")) {
		t.Fatal("caller identity changed auth-none backend rendering")
	}
	golden.CheckDir(t, "testdata/caller-identity", map[string][]byte{
		"proxy.golden": proxy,
		"web.golden":   web,
		"gate.golden":  identityArtefact(t, r, "host-b/gate-01"),
		"alice.golden": identityArtefact(t, r, "alice-default-push-example-gate-client"),
	}, *updateRender)
}

func identityRenderer(t *testing.T, root string) (Renderer, string) {
	t.Helper()
	l, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	secrets := t.TempDir()
	for name, value := range map[string]string{
		"host-b/gate-01/web/alice/default": "synthetic-alice-token",
		"host-b/proxy-01/self/example-key": "synthetic-proxy-key",
	} {
		path := filepath.Join(secrets, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return Renderer{Data: l, RootPath: root, Secrets: SecretsAt(secrets)}, secrets
}

func identityArtefact(t *testing.T, r Renderer, id string) []byte {
	t.Helper()
	files, err := r.RenderTarget(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Fatalf("%s rendered %d files, want one", id, len(files))
	}
	return files[0].Bytes
}

// reload loads r's root again: a render reads the templates its load read,
// so a test that rewrites one loads again before rendering it.
func reload(t *testing.T, r *Renderer) {
	t.Helper()
	l, err := Load(r.RootPath)
	if err != nil {
		t.Fatal(err)
	}
	r.Data = l
}
