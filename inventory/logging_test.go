package inventory

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestNodeLogging(t *testing.T) {
	var node Node
	if _, err := decodeNode([]byte("id: host-a\nlogging: {driver: json-file, options: {max-file: 3}}\n"), &node); err != nil {
		t.Fatal(err)
	}
	if node.Logging == nil || node.Logging.Driver != "json-file" || node.Logging.Options["max-file"] != "3" {
		t.Fatalf("logging = %+v", node.Logging)
	}
	root := &Root{Nodes: []Node{node}}
	copy := root.Clone()
	copy.Nodes[0].Logging.Options["max-file"] = "5"
	if node.Logging.Options["max-file"] != "3" {
		t.Fatal("clone modified original options")
	}
}

func TestNodeLoggingRefusesInvalid(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{"{}", "driver"},
		{"{driver: json-file, other: true}", "unknown key"},
		{"{driver: json-file, options: {example: [a]}}", "scalar"},
		{"{driver: json-file, options: {example: }}", "non-null scalar"},
		{"null", "mapping"},
	} {
		var node Node
		_, err := decodeNode([]byte("id: host-a\nlogging: "+tc.body+"\n"), &node)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %s", tc.body, err, tc.want)
		}
	}
}

func TestBrokenLoggingKeepsInstanceDirectory(t *testing.T) {
	for _, declaration := range []string{"logging: null", "runtime: &unset null\nlogging: *unset", "logging: {}"} {
		t.Run(declaration, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, filepath.Join(root, "nodes/node-a.yaml"), "id: node-a\n"+declaration+"\ninstances: {directory: parts}\n")
			writeFile(t, filepath.Join(root, "nodes/parts/router.yaml"), "id: router-01\nservice: example\n")
			inv, err := Load(root)
			if err != nil {
				t.Fatal(err)
			}
			if len(inv.Nodes) != 1 || inv.Nodes[0].Broken == "" {
				t.Fatalf("nodes = %+v, want only the broken node", inv.Nodes)
			}
		})
	}
}
