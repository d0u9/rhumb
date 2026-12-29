package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/internal/testfixture"
)

// certificateInspectRoot is the inspect fixture whose server holds a
// certificate, without the broken node that would stop sync before it looks at
// the store.
func certificateInspectRoot(t *testing.T) string {
	t.Helper()
	root := testfixture.BuildInspectRoot(t)
	if err := os.Remove(filepath.Join(root, "nodes", "bad.yaml")); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(root, "services", "ssserver", "confgen.yaml")
	body, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, []byte(strings.Replace(string(body),
		"  psk: {set: true}\n", "  psk: {set: true}\n  tls: {kind: certificate}\n", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}

// A certificate whose key is gone is nothing sync can complete. Check must not
// send someone to it, and sync must say so before it asks or writes anything.
func TestCertificateWithoutItsKey(t *testing.T) {
	root, secrets := certificateInspectRoot(t), t.TempDir()
	writeSecret(t, secrets, "srv/ss-srv/self/tls/cert", "example")

	var out bytes.Buffer
	if err := Call(nil, &out, io.Discard, []string{"check"}, nil, checkConfig(root, secrets)); err == nil {
		t.Fatal("check passed without the key")
	}
	if !strings.Contains(out.String(), "secret missing: srv/ss-srv/self/tls/key — what was made from it is still there") ||
		strings.Contains(out.String(), "tls/key — run secret sync") {
		t.Errorf("report = %q, want no advice to run sync for the key", out.String())
	}

	out.Reset()
	err := Call(nil, &out, io.Discard, []string{"secret", "sync"}, Values{"yes": {"true"}}, checkConfig(root, secrets))
	if err == nil || !strings.Contains(err.Error(), "what was made from srv/ss-srv/self/tls/key is still there") {
		t.Fatalf("sync = %v, want it refused", err)
	}
	if strings.Contains(out.String(), "to generate under") {
		t.Errorf("sync offered to generate: %q", out.String())
	}
	files := 0
	if err := filepath.WalkDir(secrets, func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files++
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if files != 1 {
		t.Errorf("%d files in the store, want the certificate alone", files)
	}
}

// Sync says that a certificate does not fit and goes on: replacing it is the
// decision of whoever has to tell its clients.
func TestSecretSync_ReportsACertificateThatDoesNotFit(t *testing.T) {
	root, secrets := certificateInspectRoot(t), t.TempDir()
	cert := writeSecret(t, secrets, "srv/ss-srv/self/tls/cert", "example-text")
	writeSecret(t, secrets, "srv/ss-srv/self/tls/key", "example-text")

	var out bytes.Buffer
	if err := Call(nil, &out, io.Discard, []string{"secret", "sync"}, Values{"yes": {"true"}}, checkConfig(root, secrets)); err != nil {
		t.Fatal(err)
	}
	report := out.String()
	if !strings.Contains(report, "1 certificate on disk that does not fit, left alone:\n  srv/ss-srv/self/tls/cert: ") || strings.Contains(report, "example-text") {
		t.Errorf("report = %q, want the certificate named and not quoted", report)
	}
	if !strings.Contains(report, "\ngenerated ") {
		t.Errorf("report = %q, want the missing secrets generated all the same", report)
	}
	if data, err := os.ReadFile(cert); err != nil || string(data) != "example-text" {
		t.Errorf("the certificate changed: %q, %v", data, err)
	}
}
