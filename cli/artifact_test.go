package cli

import (
	"archive/zip"
	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/secretstore"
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
		return Call(strings.NewReader(""), io.Discard, io.Discard, []string{"artifact", "export", "node:laptop", "tools"}, Values{flag: {dest}, "yes": {"true"}}, s)
	}
	dest := filepath.Join(dir, "out")
	if err := run("to", dest); err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]string{"artifacts/order.txt": "second\nfirst\n", "artifacts/parts/first/input.txt": "{{ literal }}\n"} {
		data, err := os.ReadFile(filepath.Join(dest, file))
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
	if len(z.File) != 3 || z.File[0].Name != "artifacts/order.txt" || run("zip", archive) == nil {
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
		err := Call(strings.NewReader(""), io.Discard, io.Discard, []string{"artifact", "export", "node:laptop", "tools"}, Values{"to": {dest}, "yes": {"true"}}, Settings{Root: root})
		if err == nil {
			t.Fatal("accepted", entry)
		}
		if _, err = os.Stat(dest); !os.IsNotExist(err) {
			t.Fatal("wrote failed plan", entry)
		}
	}
}

func TestArtifactRejectsStoreOverlap(t *testing.T) {
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(filepath.Join("..", "examples", "conf"))); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(root, "artifacts", "tools")
	nested := filepath.Join(src, "parts", "second", "store")
	if err := os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "sample"), []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(nested, alias); err != nil {
		t.Fatal(err)
	}
	for _, store := range []string{src, filepath.Dir(src), nested, alias, filepath.Join(alias, "new")} {
		for _, flag := range []string{"to", "zip"} {
			dest := filepath.Join(t.TempDir(), "result")
			err := Call(nil, io.Discard, io.Discard, []string{"artifact", "export", "node:laptop", "tools"}, Values{flag: {dest}, "yes": {"true"}}, Settings{Root: root, Secrets: store})
			if err == nil || !strings.Contains(err.Error(), "overlaps") {
				t.Fatal(store, err)
			}
			if _, err := os.Stat(dest); !os.IsNotExist(err) {
				t.Fatal("published rejected artifact")
			}
		}
	}
}

func TestCheckArtifactPlan(t *testing.T) {
	root := t.TempDir()
	s := Settings{Root: root, Secrets: t.TempDir()}
	for name, data := range map[string]string{"users.yaml": "users:\n  alice: {}\n", "nodes/host-a.yaml": "id: host-a\nowner: alice\nartifacts:\n  tools:\n    values:\n      enabled: {one: {}, two: {}}\n", "artifacts/tools/parts/one/input": "example"} {
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	src := filepath.Join(root, "artifacts/tools")
	if err := os.Mkdir(filepath.Join(src, "parts/two"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ manifest, want string }{
		{"", "artifact.yaml"},
		{"files: [{copy: ../file}]", "leaves"},
		{"files:\n  - tree: parts/{key}\n    each: enabled\n", "has no files"},
		{"files: [{copy: parts/one/input}]", ""},
	} {
		if tc.manifest != "" {
			if err := os.WriteFile(filepath.Join(src, "artifact.yaml"), []byte(tc.manifest), 0600); err != nil {
				t.Fatal(err)
			}
		}
		var buf strings.Builder
		err := Call(nil, &buf, io.Discard, []string{"check"}, nil, s)
		if (err == nil) != (tc.want == "") || !strings.Contains(buf.String(), tc.want) {
			t.Fatalf("%s: %v %s", tc.want, err, buf.String())
		}
		dest := filepath.Join(t.TempDir(), "out")
		err = Call(nil, io.Discard, io.Discard, []string{"artifact", "export", "node:host-a", "tools"}, Values{"to": {dest}, "yes": {"true"}}, s)
		if (err == nil) != (tc.want == "") {
			t.Fatal(tc.want, err)
		}
	}
}

func TestArtifactOverwrite(t *testing.T) {
	s := Settings{Root: filepath.Join("..", "examples", "conf")}
	args := []string{"artifact", "export", "node:laptop", "tools"}
	for _, flag := range []string{"to", "zip"} {
		t.Run(flag, func(t *testing.T) {
			dir := t.TempDir()
			dest := dir
			target := filepath.Join(dir, "artifacts", "order.txt")
			if flag == "zip" {
				dest = filepath.Join(dir, "out.zip")
				target = dest
			}
			keep := filepath.Join(dir, "keep")
			if err := os.WriteFile(keep, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			opts := Values{flag: {dest}, "yes": {"true"}}
			run := func(input string) {
				t.Helper()
				var out strings.Builder
				if err := Call(strings.NewReader(input), &out, io.Discard, args, opts, s); err != nil {
					t.Fatal(err, out.String())
				}
				if strings.Contains(out.String(), "every credential") {
					t.Fatal(out.String())
				}
			}
			run("")
			original, err := os.ReadFile(target)
			if err != nil {
				t.Fatal(err)
			}
			check := func(name string, want string) {
				t.Helper()
				if data, err := os.ReadFile(name); err != nil || string(data) != want {
					t.Fatal(name, err)
				}
			}
			delete(opts, "yes")
			if err := os.WriteFile(target, []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
			run("n\n")
			check(target, "old")
			run("y\n")
			check(target, string(original))
			if err := os.WriteFile(target, []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
			opts["yes"] = []string{"true"}
			opts["overwrite"] = []string{"true"}
			run("")
			check(target, string(original))
			check(keep, "keep")
		})
	}
}

func TestArtifactIncludesOnlySelectedExport(t *testing.T) {
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../examples/conf")); err != nil {
		t.Fatal(err)
	}
	node := filepath.Join(root, "nodes/alice/laptop.yaml")
	data, err := os.ReadFile(node)
	if err != nil {
		t.Fatal(err)
	}
	bind := func(file, user, export string) {
		content := string(data) + "\n    exports:\n      " + file + ": {user: " + user + ", export: " + export + "}\n"
		if err := os.WriteFile(node, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	bind("token.txt", "guest", "link")
	l, err := LoadValid(Settings{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	if problems := l.ArtifactProblems(root, ""); len(problems) != 0 {
		t.Fatal(problems)
	}
	dest := t.TempDir()
	run := func(store string) error {
		return Call(nil, io.Discard, io.Discard, []string{"artifact", "export", "node:laptop", "tools"}, Values{"to": {dest}, "yes": {"true"}, "overwrite": {"true"}}, Settings{Root: root, Secrets: store})
	}
	if run("") == nil || run(t.TempDir()) == nil {
		t.Fatal("accepted missing secrets")
	}
	if _, err := os.Stat(filepath.Join(dest, "artifacts")); !os.IsNotExist(err) {
		t.Fatal("partial output")
	}
	store := t.TempDir()
	res, err := secretstore.Sync(store, engine.ImpliedSecrets(l.Derived))
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.GenerateSecrets(store, res.Missing, l.Resolved, l.Manifests); err != nil {
		t.Fatal(err)
	}
	if err := run(store); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dest, "artifacts", "token.txt")
	if err := os.Chmod(file, 0644); err != nil {
		t.Fatal(err)
	}
	if err := run(store); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("unsafe overwrite")
	}
	r := engine.Renderer{Data: l, RootPath: root, Secrets: engine.SecretsAt(store)}
	ids, err := SelectTargets(&r, "user:guest export:link")
	if err != nil {
		t.Fatal(err)
	}
	want, err := r.RenderAll(ids)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(file)
	if err != nil || len(want) != 1 || len(got) == 0 || string(got) != string(want[0].Bytes) {
		t.Fatal("different from regular export")
	}
	for _, tc := range [][3]string{{"token.txt", "bob", "link"}, {"token.txt", "alice", "link"}, {"token.txt", "guest", "missing"}, {"../escape", "guest", "link"}, {"order.txt", "guest", "link"}} {
		bind(tc[0], tc[1], tc[2])
		if run(store) == nil {
			t.Errorf("accepted %v", tc)
		}
	}
}
