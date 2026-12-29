package confgen

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Each shape is loaded in all three places a manifest may write one.
func TestLoad_SecretShapes(t *testing.T) {
	for _, tc := range []struct{ name, shape, want string }{
		{"empty", "{}", ""},
		{"omitted kind with bytes", "{bytes: 12}", ""},
		{"printable", "{kind: printable}", ""},
		{"printable with bytes", "{kind: printable, bytes: 24}", ""},
		{"base64", "{kind: base64, bytes: 32}", ""},
		{"uuid", "{kind: uuid}", ""},
		{"opaque", "{kind: opaque}", ""},
		{"unknown", "{kind: base46, bytes: 32}", `kind "base46" is not one of base64, certificate, opaque, printable, uuid`},
		{"base64 without bytes", "{kind: base64}", `kind "base64" needs bytes`},
		{"uuid with bytes", "{kind: uuid, bytes: 16}", `kind "uuid" takes no bytes`},
		{"opaque with bytes", "{kind: opaque, bytes: 16}", `kind "opaque" takes no bytes`},
		{"negative bytes", "{kind: printable, bytes: -1}", "bytes -1 is negative"},
	} {
		for where, body := range map[string]string{
			"secret":                 "secret: " + tc.shape + "\n",
			"self.token":             "self:\n  token: " + tc.shape + "\n",
			"self.record.fields.one": "self:\n  record:\n    fields:\n      one: " + tc.shape + "\n",
		} {
			t.Run(tc.name+" in "+where, func(t *testing.T) {
				root := t.TempDir()
				writeFile(t, filepath.Join(root, ServicesDir, "app", ManifestFilename), "auth: none\n"+body)
				got, err := Load(root)
				if err != nil {
					t.Fatalf("Load: %v", err)
				}
				msg := problemMessage(got, got.Services[0].Dir, ManifestFilename)
				if tc.want == "" && msg != "" {
					t.Errorf("problem = %q, want none", msg)
				}
				if tc.want != "" && !strings.Contains(msg, where+": "+tc.want) {
					t.Errorf("problem = %q, want %q at %s", msg, tc.want, where)
				}
			})
		}
	}
}

func TestLoad_CertificateIsANameUnderSelf(t *testing.T) {
	const refused = `kind "certificate" makes key and cert and is written on a name under self`
	for _, tc := range []struct{ name, body, want string }{
		{"a name", "self:\n  tls: {kind: certificate}\n", ""},
		{"a set", "self:\n  tls: {kind: certificate, set: true}\n", ""},
		{"bytes", "self:\n  tls: {kind: certificate, bytes: 32}\n", `kind "certificate" takes no bytes`},
		{"the secret block", "secret: {kind: certificate}\n", refused},
		{"a field", "self:\n  tls:\n    fields:\n      pair: {kind: certificate}\n", refused},
		{"with fields", "self:\n  tls:\n    kind: certificate\n    fields:\n      note: {}\n", `kind "certificate" makes its own files and takes no fields`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, filepath.Join(root, ServicesDir, "app", ManifestFilename), "auth: none\n"+tc.body)
			got, err := Load(root)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			msg := problemMessage(got, got.Services[0].Dir, ManifestFilename)
			if (tc.want == "") != (msg == "") || !strings.Contains(msg, tc.want) {
				t.Errorf("problem = %q, want %q", msg, tc.want)
			}
		})
	}
}

func TestFieldNames_AreTheFilesOfAKind(t *testing.T) {
	got := SelfDecl{Secret: Secret{Kind: KindCertificate}}.FieldNames()
	if want := []string{CertificateCert, CertificateKey}; !slices.Equal(got, want) {
		t.Errorf("FieldNames = %v, want %v", got, want)
	}
}
