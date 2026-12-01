// Package golden compares test output with golden files.
package golden

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"unicode/utf8"
)

// CheckDir compares expected, by path under base, with the .golden
// files there, or rewrites them when update is set. A .golden file nothing
// expects is stale.
func CheckDir(t *testing.T, base string, expected map[string][]byte, update bool) {
	t.Helper()
	for name, want := range expected {
		file := filepath.Join(base, name)
		if update {
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, want, 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		got, err := os.ReadFile(file)
		if err != nil {
			t.Errorf("%s: %v; use -update for the initial baseline", name, err)
			continue
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s differs\nwant:\n%s\ngot:\n%s", name, got, want)
		}
	}
	err := filepath.WalkDir(base, func(path string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() || filepath.Ext(path) != ".golden" {
			return err
		}
		name, err := filepath.Rel(base, path)
		if err != nil {
			return err
		}
		if _, ok := expected[name]; !ok {
			t.Errorf("stale golden: %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Roots names every inventory root the engine golden tests read:
// the reverse-exit fixture, each of its variants, and the examples.
func Roots(t *testing.T) map[string]string {
	t.Helper()
	roots := map[string]string{
		"reverse-exit": filepath.Join("..", "docs", "fixtures", "reverse-exit", "conf"),
		"examples":     filepath.Join("..", "examples", "conf"),
	}
	variants, err := filepath.Glob(filepath.Join("..", "docs", "fixtures", "reverse-exit", "variants", "*", "conf"))
	if err != nil {
		t.Fatal(err)
	}
	for _, root := range variants {
		roots["reverse-exit-"+filepath.Base(filepath.Dir(root))] = root
	}
	return roots
}

// realNames are the programs the fixtures and examples are written for.
// FakeRoot renames them, so no golden names a real program.
var realNames = regexp.MustCompile(`MICROBIN|microbin|Caddyfile|caddy|hysteria2|hysteria|hy2|ssserver|sslocal|\bss\b|smbpasswd|smbd|\bsmb\b|SMB|Samba|samba|realm|xray|sing-box|singbox|Shadowsocks|shadowsocks|ghcr\.io`)

var fakeNames = map[string]string{
	"MICROBIN": "PASTE", "microbin": "example-paste",
	"Caddyfile": "Proxyfile", "caddy": "example-proxy",
	"hysteria2": "example-quic", "hysteria": "example-quic", "hy2": "eq",
	"ssserver": "example-server", "sslocal": "example-local", "ss": "xs",
	"smbpasswd": "sharepasswd", "smbd": "shared", "smb": "share", "SMB": "SHARE",
	"Samba": "Example-share", "samba": "example-share",
	"realm": "example-relay", "xray": "example-tunnel",
	"sing-box": "example-app", "singbox": "example-app",
	"Shadowsocks": "Example-tunnel", "shadowsocks": "example-tunnel",
	"ghcr.io": "registry.example.com",
}

// FakeRoot copies root with every real program name in its paths and
// text files replaced by an invented one.
func FakeRoot(t *testing.T, root string) string {
	t.Helper()
	rename := func(s string) string {
		return realNames.ReplaceAllStringFunc(s, func(m string) string { return fakeNames[m] })
	}
	dst := t.TempDir()
	err := filepath.WalkDir(root, func(path string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if utf8.Valid(data) {
			data = []byte(rename(string(data)))
		}
		out := filepath.Join(dst, rename(rel))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		return os.WriteFile(out, data, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

// NormalizeRoot replaces the temporary fixture path in golden output.
func NormalizeRoot(root string, data []byte) []byte {
	return bytes.ReplaceAll(data, []byte(root), []byte("<root>"))
}
