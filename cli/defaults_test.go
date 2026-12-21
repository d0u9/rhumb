package cli

import (
	"bytes"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/internal/testfixture"
	"github.com/d0u9/rhumb/render"
)

func TestServiceDefaultsJSON(t *testing.T) {
	root := t.TempDir()
	write := func(path, content string) {
		testfixture.WriteFile(t, filepath.Join(root, path), content)
	}
	write("services/example/confgen.yaml", "auth: none\ndefaults: document\ntemplate: config.tmpl\noutput: config.json\n")
	write("nodes/host-a.yaml", "invalid: [")
	write("hosts.yaml", "invalid: [")
	const data = "name: example\ncount: 3\nenabled: true\nlist: [one, 2, null]\nnested: {value: 1.5}\ndate: 2026-01-01\noctal: 010\nanswer: yes\n"
	const want = "{\"answer\":\"yes\",\"count\":3,\"date\":\"2026-01-01T00:00:00Z\",\"enabled\":true,\"list\":[\"one\",2,null],\"name\":\"example\",\"nested\":{\"value\":1.5},\"octal\":8}"
	query := func(service string) (string, error) {
		var out bytes.Buffer
		err := Execute([]string{"defaults", service}, nil, &out, io.Discard, Settings{Root: root, Secrets: filepath.Join(root, "absent")})
		return out.String(), err
	}
	checkError := func(service string) {
		t.Helper()
		out, err := query(service)
		file := filepath.Join("services", service, "defaults.yaml")
		if err == nil || out != "" || !strings.Contains(err.Error(), service) ||
			strings.Count(err.Error(), file) != 1 || strings.Contains(err.Error(), root) {
			t.Fatalf("defaults %s: output %q, error %v", service, out, err)
		}
	}
	checkError("unknown")
	checkError("example")
	write("services/example/defaults.yaml", "invalid: [")
	checkError("example")
	write("services/example/defaults.yaml", "- one\n- two\n")
	checkError("example")
	write("services/example/defaults.yaml", data)
	out, err := query("example")
	if err != nil || out != want+"\n" {
		t.Fatalf("defaults: %q, %v", out, err)
	}
	for _, kind := range []string{confgen.DefaultsDocument, confgen.DefaultsElement} {
		rendered, err := render.Render(render.Input{
			Defaults: []byte(data), DefaultsKind: kind, Template: "{{ toJSON (defaults) }}",
		})
		if err != nil || string(rendered) != strings.TrimSpace(out) {
			t.Fatalf("%s template defaults: %q, %v", kind, rendered, err)
		}
	}
}
