package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/secretstore"
	"github.com/d0u9/rhumb/validate"
)

func storeOf(m Renderer) string { return string(m.Secrets.(secretstore.Dir)) }

func copySecret(t *testing.T, store, from, to string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(store, from))
	if err != nil {
		t.Fatal(err)
	}
	writeStored(t, store, to, string(data))
}

func writeStored(t *testing.T, store, path, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(store, path), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCertificateProblems(t *testing.T) {
	const (
		serverCert = "node-1/server/self/tls/main/cert"
		serverKey  = "node-1/server/self/tls/main/key"
		proxyCert  = "node-1/proxy/self/front/cert"
	)
	for _, tc := range []struct {
		name  string
		spoil func(t *testing.T, store string)
		want  string
	}{
		{"as generated", func(*testing.T, string) {}, ""},
		{"the certificate of another key", func(t *testing.T, store string) { copySecret(t, store, proxyCert, serverCert) }, "private key does not match public key"},
		{"no PEM certificate", func(t *testing.T, store string) { writeStored(t, store, serverCert, "example-text") }, "failed to find any PEM data in certificate input"},
		{"no PEM key", func(t *testing.T, store string) { writeStored(t, store, serverKey, "example-text") }, "failed to find any PEM data in key input"},
		{"a missing key, which is a missing secret", func(t *testing.T, store string) {
			if err := os.Remove(filepath.Join(store, serverKey)); err != nil {
				t.Fatal(err)
			}
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, m := certificateRoot(t, "{optional: true}")
			tc.spoil(t, storeOf(m))
			problems := CertificateProblems(l, m.Secrets)
			if tc.want == "" {
				if len(problems) != 0 {
					t.Fatalf("problems = %v, want none", problems)
				}
				return
			}
			if len(problems) != 1 || !strings.HasPrefix(problems[0].Message, serverCert+": ") || !strings.Contains(problems[0].Message, tc.want) {
				t.Fatalf("problems = %v, want %q for %s alone", problems, tc.want, serverCert)
			}
			if strings.Contains(problems[0].Message, "example-text") {
				t.Error("the problem quotes the file")
			}
			found := false
			for _, issue := range validate.Check(CheckInputWithSecrets(l, storeOf(m))) {
				found = found || issue.Message == problems[0].Message
			}
			if !found {
				t.Error("check does not report it")
			}
		})
	}
}

// A new published name leaves the certificate behind. Following the advice,
// deleting it and generating again, settles it and keeps the public key.
func TestCertificateProblems_AfterANameChanges(t *testing.T) {
	_, m := certificateRoot(t, "{optional: true}")
	node := filepath.Join(m.RootPath, "nodes", "node-1.yaml")
	body, err := os.ReadFile(node)
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(string(body), "ports: {in: 1007}", "ports: {in: {port: 1007, published: new.example.com}}", 1)
	if changed == string(body) {
		t.Fatal("the fixture has no such port")
	}
	if err := os.WriteFile(node, []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}
	l, err := Load(m.RootPath)
	if err != nil {
		t.Fatal(err)
	}
	problems := CertificateProblems(l, m.Secrets)
	if len(problems) != 1 || !strings.Contains(problems[0].Message, "made for [server] and not for [new.example.com]") {
		t.Fatalf("problems = %v, want the names compared", problems)
	}

	cert := filepath.Join(storeOf(m), "node-1/server/self/tls/main/cert")
	if err := os.Remove(cert); err != nil {
		t.Fatal(err)
	}
	res, err := secretstore.Sync(storeOf(m), ImpliedSecrets(l.Derived))
	if err != nil {
		t.Fatal(err)
	}
	if err := GenerateSecrets(storeOf(m), res.Missing, l.Derived, l.Manifests); err != nil {
		t.Fatal(err)
	}
	if problems := CertificateProblems(l, m.Secrets); len(problems) != 0 {
		t.Errorf("problems = %v after signing again", problems)
	}
}

// A certificate brought from elsewhere may be made for more names and serves
// all the same.
func TestCertificateProblems_MoreNamesThanNeeded(t *testing.T) {
	l, _ := certificateRoot(t, "{optional: true}")
	for _, tc := range []struct {
		names []string
		want  int
	}{
		{[]string{"other.example.com", "server"}, 0},
		{[]string{"other.example.com"}, 1},
	} {
		store := t.TempDir()
		paths := ImpliedSecrets(l.Derived)
		if err := secretstore.Generate(store, paths, func(p secretstore.Path) (secretstore.Request, bool) {
			shape, _ := SecretShape(l.Resolved, l.Manifests, p)
			names := l.Derived.CertificateNames(p.Instance)
			if p.Instance == "node-1/server" {
				names = tc.names
			}
			return secretstore.Request{Shape: shape, Names: func() []string { return names }}, true
		}); err != nil {
			t.Fatal(err)
		}
		if got := CertificateProblems(l, SecretsAt(store)); len(got) != tc.want {
			t.Errorf("made for %v: problems = %v, want %d", tc.names, got, tc.want)
		}
	}
}
