package secretstore

import (
	"crypto/tls"
	"crypto/x509"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/publish"
)

var (
	tlsKey  = Path{Instance: "node-1/app", Port: SelfPort, Name: "tls", Key: "main", Field: confgen.CertificateKey}
	tlsCert = Path{Instance: "node-1/app", Port: SelfPort, Name: "tls", Key: "main", Field: confgen.CertificateCert}
)

func certificateRequest(names ...string) func(Path) (Request, bool) {
	return func(Path) (Request, bool) {
		return Request{
			Shape: confgen.Secret{Kind: confgen.KindCertificate},
			Names: func() []string { return names },
		}, true
	}
}

// loadPair reads the pair as a program does, which fails unless they match.
func loadPair(t *testing.T, root string) *x509.Certificate {
	t.Helper()
	pair, err := tls.LoadX509KeyPair(filepath.Join(root, tlsCert.String()), filepath.Join(root, tlsKey.String()))
	if err != nil {
		t.Fatal(err)
	}
	return pair.Leaf
}

func readFile(t *testing.T, root string, p Path) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, p.String()))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestGenerate_CertificatePair(t *testing.T) {
	root := t.TempDir()
	names := []string{"a.example.com", "b.example.com"}
	if err := Generate(root, []Path{tlsCert, tlsKey}, certificateRequest(names...)); err != nil {
		t.Fatal(err)
	}
	cert := loadPair(t, root)
	if !slices.Equal(cert.DNSNames, names) || cert.Subject.CommonName != names[0] {
		t.Errorf("names = %v, common name %q; want %v", cert.DNSNames, cert.Subject.CommonName, names)
	}
	if cert.IsCA {
		t.Error("the certificate is an authority")
	}
	if now := time.Now(); !cert.NotBefore.Before(now) || cert.NotAfter.Before(now.Add(3649*24*time.Hour)) {
		t.Errorf("valid from %s to %s", cert.NotBefore, cert.NotAfter)
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	if _, err := cert.Verify(x509.VerifyOptions{DNSName: names[1], Roots: roots}); err != nil {
		t.Errorf("a client that trusts the certificate refuses it: %v", err)
	}
	for _, p := range []Path{tlsKey, tlsCert} {
		info, err := os.Stat(filepath.Join(root, p.String()))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: mode %v, %v; want 0600", p, info, err)
		}
	}
}

// Deleting the certificate alone is how one is replaced: its key stays, and so
// does what clients that pin the public key hold.
func TestGenerate_SignsAgainWithTheKeyThere(t *testing.T) {
	root := t.TempDir()
	if err := Generate(root, []Path{tlsCert, tlsKey}, certificateRequest("old.example.com")); err != nil {
		t.Fatal(err)
	}
	key, before := readFile(t, root, tlsKey), loadPair(t, root)
	if err := os.Remove(filepath.Join(root, tlsCert.String())); err != nil {
		t.Fatal(err)
	}
	if err := Generate(root, []Path{tlsCert}, certificateRequest("new.example.com")); err != nil {
		t.Fatal(err)
	}
	after := loadPair(t, root)
	if readFile(t, root, tlsKey) != key || !slices.Equal(before.RawSubjectPublicKeyInfo, after.RawSubjectPublicKeyInfo) {
		t.Error("the key changed")
	}
	if !slices.Equal(after.DNSNames, []string{"new.example.com"}) {
		t.Errorf("names = %v, want the new one", after.DNSNames)
	}
}

// A credential that cannot be made leaves the whole store as it was, whichever
// place it has among the missing ones.
func TestGenerate_CertificateRefusalsWriteNothing(t *testing.T) {
	token := Path{Instance: "node-1/app", Port: SelfPort, Name: "token"}
	for _, tc := range []struct {
		name, want string
		there      Path
		text       string
		missing    Path
	}{
		{"no key", "there is a certificate and no key", tlsCert, "example", tlsKey},
		{"key is not PEM", "not a PEM", tlsKey, "example-key-text", tlsCert},
		{"key does not parse", "not a valid PKCS #8", tlsKey, "-----BEGIN PRIVATE KEY-----\nZXhhbXBsZQ==\n-----END PRIVATE KEY-----\n", tlsCert},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if err := publish.Create(filepath.Join(root, tc.there.String()), []byte(tc.text), 0o600, 0o700); err != nil {
				t.Fatal(err)
			}
			err := Generate(root, []Path{token, tc.missing}, func(p Path) (Request, bool) {
				if p == token {
					return Request{}, true
				}
				return certificateRequest("a.example.com")(p)
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Generate = %v, want %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "example-key-text") {
				t.Error("the error quotes the key file")
			}
			for _, p := range []Path{token, tc.missing} {
				if _, err := os.Stat(filepath.Join(root, p.String())); !os.IsNotExist(err) {
					t.Errorf("%s was written: %v", p, err)
				}
			}
		})
	}
}

// The key goes first: an interrupted run then leaves a key alone, which the
// next one signs with, and never a certificate whose key is lost.
func TestMakeCredential_WritesTheKeyFirst(t *testing.T) {
	credential := tlsKey
	credential.Field = ""
	req, _ := certificateRequest("a.example.com")(credential)
	files, err := makeCredential("root", credential, req, map[Path]bool{tlsCert: true, tlsKey: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || filepath.Base(files[0].path) != confgen.CertificateKey || filepath.Base(files[1].path) != confgen.CertificateCert {
		t.Errorf("%d files, want the key and then the certificate", len(files))
	}
}

func TestGenerate_CertificateForALongName(t *testing.T) {
	root := t.TempDir()
	long := strings.Repeat("a", 60) + ".example.com"
	if err := Generate(root, []Path{tlsCert, tlsKey}, certificateRequest(long)); err != nil {
		t.Fatal(err)
	}
	cert := loadPair(t, root)
	if cert.Subject.CommonName != "" || !slices.Equal(cert.DNSNames, []string{long}) {
		t.Errorf("common name %q, names %v; want the long name among the names alone", cert.Subject.CommonName, cert.DNSNames)
	}
	if err := cert.VerifyHostname(long); err != nil {
		t.Error(err)
	}
}
