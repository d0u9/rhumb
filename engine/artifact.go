package engine

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"text/template"

	"github.com/d0u9/rhumb/diag"
	"github.com/d0u9/rhumb/internal/relpath"
	"github.com/d0u9/rhumb/inventory"
	"gopkg.in/yaml.v3"
)

type artifactEntry struct{ Copy, Template, Tree, Output, Each string }
type artifactPlan struct {
	root   *os.Root
	prefix string
	files  []File
	claims relpath.Tree
	input  struct {
		Node   string
		Values map[string]any
	}
	order map[string][]string
}

func component(key string) error {
	if strings.Contains(key, "/") {
		return fmt.Errorf("expected a single name: %q", key)
	}
	return relpath.CheckPath(key)
}

// ArtifactFiles renders only dependencies declared by this node binding.
func (l Loaded) ArtifactFiles(root, secrets, node, name string, archive bool) ([]File, error) {
	return l.artifactFiles(root, secrets, node, name, true, archive)
}

func (l Loaded) artifactFiles(root, secrets, node, name string, render, archive bool) ([]File, error) {
	if err := component(node); err != nil {
		return nil, err
	}
	if err := component(name); err != nil {
		return nil, err
	}
	n, ok := l.Inv.NodeByID(node)
	if !ok {
		return nil, fmt.Errorf("unknown node %q", node)
	}
	binding, ok := n.Artifacts[name]
	if !ok {
		return nil, fmt.Errorf("node %q has no artifact %q", node, name)
	}
	dir := path.Join("artifacts", name)
	if err := checkArtifactBoundary(filepath.Join(root, dir), secrets); err != nil {
		return nil, err
	}
	base, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer base.Close()
	if _, err = regularPath(base, dir, true); err != nil {
		return nil, err
	}
	src, err := base.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer src.Close()
	p := artifactPlan{root: src, claims: make(relpath.Tree), prefix: path.Join(node, name)}
	if !archive {
		p.prefix = NodeExportDestinations([]string{p.prefix})[0]
	}
	p.input.Node = node
	if err = p.values(binding); err != nil {
		return nil, err
	}
	if _, err = regularPath(src, "artifact.yaml", false); err != nil {
		return nil, err
	}
	data, err := src.ReadFile("artifact.yaml")
	if err != nil {
		return nil, err
	}
	var manifest struct{ Files []artifactEntry }
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err = dec.Decode(&manifest); err != nil {
		return nil, err
	}
	if dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("expected one artifact document")
	}
	for i, entry := range manifest.Files {
		if err = p.expand(entry); err != nil {
			return nil, fmt.Errorf("artifact %s files[%d]: %w", name, i, err)
		}
	}
	if len(binding.Exports) > 0 {
		if err := p.includeExports(l, binding.Exports, root, secrets, node, render); err != nil {
			return nil, err
		}
	}
	if len(p.files) == 0 {
		return nil, errors.New("empty artifact")
	}
	return p.files, nil
}

func (p *artifactPlan) values(a inventory.Artifact) error {
	v := a.Values
	p.order = make(map[string][]string)
	if v.IsZero() {
		return nil
	}
	if v.Kind != yaml.MappingNode {
		return errors.New("artifact values must be a mapping")
	}
	if err := v.Decode(&p.input.Values); err != nil {
		return err
	}
	for i := 0; i < len(v.Content); i += 2 {
		key, m := v.Content[i], v.Content[i+1]
		if key.Tag != "!!str" {
			return errors.New("expected string value names")
		}
		if m.Kind != yaml.MappingNode {
			continue
		}
		var keys []string
		for j := 0; j < len(m.Content); j += 2 {
			k := m.Content[j]
			if k.Tag != "!!str" {
				return errors.New("expected string mapping keys")
			}
			keys = append(keys, k.Value)
		}
		p.order[key.Value] = keys
	}
	return nil
}

func (p *artifactPlan) keys(name string) ([]string, error) {
	keys, ok := p.order[name]
	if !ok {
		return nil, fmt.Errorf("each requires a mapping: %q", name)
	}
	return keys, nil
}

func (p *artifactPlan) expand(e artifactEntry) error {
	if e.Each == "" {
		return p.add(e)
	}
	if e.Copy != "" || e.Template != "" || e.Tree == "" || strings.Count(e.Tree, "{key}") != 1 || e.Output != "" && strings.Count(e.Output, "{key}") != 1 {
		return errors.New("each requires a tree and one {key} per path")
	}
	keys, err := p.keys(e.Each)
	if err != nil {
		return err
	}
	for _, key := range keys {
		if err := component(key); err != nil {
			return err
		}
		item := e
		item.Tree = strings.ReplaceAll(e.Tree, "{key}", key)
		item.Output = strings.ReplaceAll(e.Output, "{key}", key)
		before := len(p.files)
		if err := p.add(item); err != nil {
			return err
		}
		if len(p.files) == before {
			return fmt.Errorf("selected tree %q has no files", item.Tree)
		}
	}
	return nil
}

func regularPath(root *os.Root, name string, dir bool) (fs.FileInfo, error) {
	if err := relpath.CheckPath(name); err != nil {
		return nil, err
	}
	var info fs.FileInfo
	current := ""
	for part := range strings.SplitSeq(name, "/") {
		current = path.Join(current, part)
		var err error
		info, err = root.Lstat(current)
		if err != nil {
			return nil, err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return nil, fmt.Errorf("symbolic link: %s", current)
		}
	}
	if dir && !info.IsDir() || !dir && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("unexpected file type: %s", name)
	}
	return info, nil
}

func (p *artifactPlan) add(e artifactEntry) error {
	source := cmp.Or(e.Copy, e.Template, e.Tree)
	if source == "" || e.Copy != "" && e.Template != "" || e.Tree != "" && (e.Copy != "" || e.Template != "") {
		return errors.New("choose one copy, template or tree")
	}
	out := cmp.Or(e.Output, source)
	if err := relpath.CheckPath(out); err != nil {
		return err
	}
	if e.Tree == "" {
		return p.file(source, out, e.Template != "")
	}
	if _, err := regularPath(p.root, source, true); err != nil {
		return err
	}
	return fs.WalkDir(p.root.FS(), source, func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		return p.file(name, path.Join(out, strings.TrimPrefix(name, source+"/")), false)
	})
}

func (p *artifactPlan) file(name, out string, render bool) error {
	info, err := regularPath(p.root, name, false)
	if err != nil {
		return err
	}
	dest := path.Join(p.prefix, out)
	if err = p.claims.AddFile(dest); err != nil {
		return err
	}
	data, err := p.root.ReadFile(name)
	if err != nil {
		return err
	}
	if render {
		t, err := template.New(name).Option("missingkey=error").Funcs(template.FuncMap{"keys": p.keys}).Parse(string(data))
		if err != nil {
			return err
		}
		var buf bytes.Buffer
		if err = t.Execute(&buf, p.input); err != nil {
			return err
		}
		data = buf.Bytes()
	}
	p.files = append(p.files, File{Path: dest, Bytes: data, Executable: info.Mode()&0111 != 0})
	return nil
}

// ArtifactProblems checks every declared binding through the export planner.
// Ordinary exports only plan their selected artifact.
func (l Loaded) ArtifactProblems(root, secrets string) []diag.Problem {
	var issues []diag.Problem
	for _, node := range l.Inv.UsableNodes() {
		for _, name := range slices.Sorted(maps.Keys(node.Artifacts)) {
			if _, err := l.artifactFiles(root, secrets, node.ID, name, false, false); err != nil {
				issues = append(issues, diag.OutputProblem(node.Path, fmt.Sprintf("artifact %q: %v", name, err)))
			}
		}
	}
	return issues
}

// Resolve existing ancestors too, since a configured store may not yet exist.
func resolvedPath(name string) (string, error) {
	abs, err := filepath.Abs(name)
	if err != nil {
		return "", err
	}
	current := abs
	for {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			suffix, err := filepath.Rel(current, abs)
			if err != nil {
				return "", err
			}
			return filepath.Join(resolved, suffix), nil
		}
		if !errors.Is(err, fs.ErrNotExist) || filepath.Dir(current) == current {
			return "", err
		}
		current = filepath.Dir(current)
	}
}

func checkArtifactBoundary(source, secrets string) error {
	if secrets == "" {
		return nil
	}
	src, err := resolvedPath(source)
	if err != nil {
		return err
	}
	store, err := resolvedPath(secrets)
	if err != nil {
		return err
	}
	src, store = strings.TrimSuffix(filepath.ToSlash(src), "/"), strings.TrimSuffix(filepath.ToSlash(store), "/")
	if relpath.PathEncloses(src, store) || relpath.PathEncloses(store, src) {
		return errors.New("artifact source overlaps the secrets directory")
	}
	return nil
}

// Reserve all output paths and resolve each dependency before reading secrets.
func (p *artifactPlan) includeExports(l Loaded, refs map[string]inventory.ArtifactExport, root, secrets, node string, render bool) error {
	outputs := slices.Sorted(maps.Keys(refs))
	ids := make([]string, len(outputs))
	for i, out := range outputs {
		if err := relpath.CheckPath(out); err != nil {
			return err
		}
		outputs[i] = path.Join(p.prefix, out)
		if err := p.claims.AddFile(outputs[i]); err != nil {
			return err
		}
		if l.Derived == nil {
			return errors.New("cannot resolve artifact exports without a derived model")
		}
		id, err := l.Derived.ArtifactTarget(node, refs[out])
		if err != nil {
			return fmt.Errorf("artifact output %q: %w", out, err)
		}
		ids[i] = id
	}
	if !render {
		return nil
	}
	if secrets == "" {
		return errors.New("artifact exports require a configured secrets directory")
	}
	r := Renderer{Data: l, RootPath: root, Secrets: SecretsAt(secrets)}
	for i, id := range ids {
		files, err := r.RenderAll([]string{id})
		if err != nil {
			return err
		}
		if len(files) != 1 || files[0].Executable {
			return fmt.Errorf("artifact output %q requires one non-executable export", outputs[i])
		}
		p.files = append(p.files, File{Path: outputs[i], Bytes: files[0].Bytes})
	}
	return nil
}
