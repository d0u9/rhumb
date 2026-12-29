package confgen

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestLoad_UpstreamCertificate(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"upstream", "upstream: {certificate: {optional: true}}\n", ""},
		{"unknown", "upstream: {certificates: {}}\n", `upstream "certificates" is not "shared", "values" or "certificate"`},
		{"link", "link: {from: {certificate: {}}}\n", `link.from takes no "certificate"`},
		{"dial", "dials: {peer: {service: other, port: web, certificate: {}}}\n", `unknown dial "peer" field "certificate"`},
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
