package golden

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/d0u9/rhumb/confgen"
)

// AddContextTemplates gives graph-only fixture services a synthetic role.
// It updates the loaded manifests and the temporary root for callers that
// load it again, such as the DNS command.
func AddContextTemplates(t *testing.T, root string, manifests map[string]confgen.Manifest, dirs map[string]string) {
	t.Helper()
	const template = `{{toJSON (dict "instance" instance "node" node "upstream" upstream "upstreams" upstreams "links" links "downstreams" downstreams "members" members)}}
{{range $port, $number := (instance).ports}}{{toJSON (dict "port" $port "principals" (principals $port))}}
{{end}}`
	for service, manifest := range manifests {
		if len(manifest.Renders()) != 0 {
			continue
		}
		manifest.Expanded = nil
		manifest.Defaults = confgen.DefaultsDocument
		manifest.Template = "test-context.tmpl"
		manifest.Output = "context.txt"
		manifests[service] = manifest

		dir := filepath.Join(root, dirs[service])
		path := filepath.Join(dir, confgen.ManifestFilename)
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		body = fmt.Appendf(body, "\ntemplate: %s\ndefaults: %s\noutput: %s\n", manifest.Template, manifest.Defaults, manifest.Output)
		if err := os.WriteFile(path, body, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, manifest.Template), []byte(template), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
