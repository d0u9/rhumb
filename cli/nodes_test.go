package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"path/filepath"
	"testing"

	"github.com/d0u9/rhumb/internal/testfixture"
)

func TestNodesJSON(t *testing.T) {
	root := t.TempDir()
	write := func(path, data string) { testfixture.WriteFile(t, filepath.Join(root, path), data) }
	check := func(want string, args ...string) {
		t.Helper()
		var out bytes.Buffer
		err := Execute(append([]string{"nodes", "--json"}, args...), nil, &out, io.Discard, Settings{Root: root})
		if want == "" {
			if err == nil || out.Len() != 0 {
				t.Fatalf("expected failure without output, got %v %s", err, &out)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		var got bytes.Buffer
		if err := json.Compact(&got, out.Bytes()); err != nil || got.String() != want {
			t.Fatalf("got %s (%v)", &out, err)
		}
	}
	write("networks.yaml", "networks: [{name: internet}]\nuniversal: internet\n")
	check(`{"nodes":[]}`)
	write("hosts.yaml", "hosts: {host-a: {endpoints: {internet: {address: host-a.example.test}}}}\n")
	write("nodes/home/z.yaml", "id: z\nhost: host-a\nplatform: linux/amd64\ninstances: {directory: z.instances}\n")
	write("nodes/home/z.instances/main.yaml", "id: web\nservice: example\n")
	write("services/example/confgen.yaml", "auth: none\ndefaults: document\ntemplate: example.tmpl\noutput: example.txt\n")
	write("services/example/example.tmpl", "example configuration\n")
	write("nodes/home/z.external/main.yaml", "invalid: [")
	write("nodes/m.yaml", "id: m\n")
	const a = `{"id":"m","group":null,"path":"nodes/m.yaml","host":null,"platform":null}`
	const z = `{"id":"z","group":"home","path":"nodes/home/z.yaml","host":"host-a","platform":"linux/amd64"}`
	check(`{"nodes":[` + a + "," + z + `]}`)
	check(`{"nodes":[`+z+`]}`, "--node", "z")
	check("", "--node", "missing")
	write("nodes/m.yaml", "id: m\ninstances: [{id: app, service: example}]\n")
	check(`{"nodes":[` + a + "," + z + `]}`)
	write("nodes/cloud/m.yaml", "id: m\n")
	check("")
	write("nodes/cloud/m.yaml", "invalid: [")
	check("", "--node", "z")
}
