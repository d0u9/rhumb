package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/internal/testfixture"
)

func TestNodeDiagnostics(t *testing.T) {
	root := t.TempDir()
	write := func(name, data string) { testfixture.WriteFile(t, filepath.Join(root, name), data) }
	fail := func(dir, want string, flags ...string) {
		t.Helper()
		var out, diag bytes.Buffer
		err := run(append([]string{"--root", dir, "nodes", "--json"}, flags...), nil, &out, &diag)
		if err == nil || out.Len() != 0 || !strings.Contains(err.Error(), want) {
			t.Fatalf("expected %q without stdout, got %v, %q", want, err, out.String())
		}
		message := diag.String() + err.Error()
		if strings.Contains(message, root) || strings.Contains(message, "sample") {
			t.Fatal("diagnostic includes path or input value")
		}
	}
	const invalid = "cannot load or validate inventory"
	fail(filepath.Join(root, "missing"), invalid)
	write("networks.yaml", "networks: [{name: internet}]\nuniversal: internet\n")
	write("nodes/--.yaml", "id: '--'\n")
	fail(root, "needs an argument", "--node")
	fail(root, "takes one value", "--node", "missing", "--node=--")
	fail(root, "takes one value", "--json")
	fail(root, "unknown node", "--node", "sample")
	write("nodes/a.yaml", "id: a\naccounts: {alice: {uid: sample}}\n")
	fail(root, invalid)
	write("nodes/a.yaml", "id: a\nplatform: !!binary bGludXgv/w==\n")
	fail(root, invalid)
	write("nodes/a.yaml", "id: a\n")
	write("nodes/.yaml", "{}\n")
	fail(root, invalid)
}
