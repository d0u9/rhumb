package cli

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestArtifactExample(t *testing.T) {
	root := filepath.Join("..", "examples", "conf")
	dir := t.TempDir()
	s := Settings{Root: root, Secrets: filepath.Join(dir, "absent")}
	run := func(flag, dest string) error {
		return Call(strings.NewReader(""), io.Discard, []string{"artifact", "export", "node:laptop", "tools"}, Values{flag: {dest}}, s)
	}
	dest := filepath.Join(dir, "out")
	if err := run("to", dest); err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]string{"order.txt": "second\nfirst\n", "parts/first/input.txt": "{{ literal }}\n"} {
		data, err := os.ReadFile(filepath.Join(dest, "laptop", "tools", file))
		if err != nil || string(data) != want {
			t.Fatalf("%q: %v", data, err)
		}
	}
	if run("to", dest) == nil {
		t.Fatal("reused destination")
	}
	archive := filepath.Join(dir, "new.zip")
	if err := run("zip", archive); err != nil {
		t.Fatal(err)
	}
	z, err := zip.OpenReader(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	if len(z.File) != 3 || run("zip", archive) == nil {
		t.Fatal("unexpected archive")
	}
}

func TestArtifactBoundary(t *testing.T) {
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(filepath.Join("..", "examples", "conf"))); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(root, "artifacts/tools")
	if err := os.Symlink("../../users.yaml", filepath.Join(src, "link")); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []string{
		"copy: ../users.yaml",
		"copy: link",
		"copy: order.tmpl\n    output: ../escape",
		"copy: order.tmpl\n  - copy: order.tmpl",
		"tree: parts/{key}\n    each: absent",
		"copy: missing",
	} {
		if err := os.WriteFile(filepath.Join(src, "artifact.yaml"), []byte("files:\n  - "+entry+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(t.TempDir(), "new")
		err := Call(strings.NewReader(""), io.Discard, []string{"artifact", "export", "node:laptop", "tools"}, Values{"to": {dest}}, Settings{Root: root})
		if err == nil {
			t.Fatal("accepted", entry)
		}
		if _, err = os.Stat(dest); !os.IsNotExist(err) {
			t.Fatal("wrote failed plan", entry)
		}
	}
}
