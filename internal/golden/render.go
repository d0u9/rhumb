package golden

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/d0u9/rhumb/confgen"
)

// AddContextTemplates gives graph-only fixture services of root a synthetic
// template, writing it and the manifest keys naming it. It edits files
// only: a caller that renders loads root again, as every render reads the
// templates its load read.
func AddContextTemplates(t *testing.T, root string) {
	t.Helper()
	const template = `{{toJSON (dict "instance" instance "node" node "upstream" upstream "upstreams" upstreams "links" links "downstreams" downstreams "members" members)}}
{{range $port, $number := (instance).ports}}{{toJSON (dict "port" $port "principals" (principals $port))}}
{{end}}`
	services, err := confgen.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, svc := range services.Services {
		if svc.Invalid || len(svc.Manifest.Renders()) != 0 {
			continue
		}
		const name, output = "test-context.tmpl", "context.txt"
		dir := filepath.Join(root, svc.Dir)
		path := filepath.Join(dir, confgen.ManifestFilename)
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		body = fmt.Appendf(body, "\ntemplate: %s\ndefaults: %s\noutput: %s\n", name, confgen.DefaultsDocument, output)
		if err := os.WriteFile(path, body, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(template), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
