package confgen

import (
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// TemplateSuffix marks a file of a Tree that is rendered rather than copied.
// It is removed from the output name.
const TemplateSuffix = ".tmpl"

// CheckOutput refuses an output path that cannot be written where it is
// meant to be: one leaving the instance's directory, one that is not
// written the one way it could be, one holding a byte that would break a
// list of paths, and one taking the name of the instance's manifest.
func CheckOutput(p string) error {
	switch {
	case p == "":
		return errors.New("output is empty")
	case path.IsAbs(p) || strings.HasPrefix(p, "/"):
		return fmt.Errorf("output %q is absolute; it is relative to the instance's directory", p)
	case strings.Contains(p, `\`):
		return fmt.Errorf("output %q holds a backslash; write directories with /", p)
	case path.Clean(p) != p:
		return fmt.Errorf("output %q is not clean: write %q", p, path.Clean(p))
	case p == ".":
		return fmt.Errorf("output %q is the instance's directory itself", p)
	case p == ".." || strings.HasPrefix(p, "../"):
		return fmt.Errorf("output %q leaves the instance's directory", p)
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("output %q holds a control character", p)
		}
	}
	// An export holds one manifest per instance, found by its name; a
	// second one deeper down would be read as another instance's.
	if path.Base(p) == "manifest.yaml" {
		return fmt.Errorf("output %q: manifest.yaml is the name of the instance's manifest", p)
	}
	return nil
}

// checkTreeDir refuses a tree that is not a plain relative directory of the
// service.
func checkTreeDir(dir string) error {
	if path.IsAbs(dir) || path.Clean(dir) != dir || dir == "." || dir == ".." || strings.HasPrefix(dir, "../") {
		return fmt.Errorf("tree %q: name a directory inside the service", dir)
	}
	if dir == PartialsDir || strings.HasPrefix(dir, PartialsDir+"/") {
		return fmt.Errorf("tree %q: %s/ holds partials, which are never written", dir, PartialsDir)
	}
	return nil
}

// MatchExclude reports whether an exclude pattern names rel, a path inside
// a tree, which is a directory when dir is set. The rule is a small part of
// gitignore's: a pattern without / matches the last element at any depth;
// one with / matches the whole path; a trailing / matches a directory, and
// so everything below it.
func MatchExclude(pattern, rel string, dir bool) bool {
	if strings.HasSuffix(pattern, "/") {
		if !dir {
			return false
		}
		pattern = strings.TrimSuffix(pattern, "/")
	}
	if !strings.Contains(pattern, "/") {
		ok, _ := path.Match(pattern, path.Base(rel))
		return ok
	}
	ok, _ := path.Match(pattern, rel)
	return ok
}

// expand fills m.Expanded from m's files, every Tree replaced by the files
// below it, and checks the outputs of all of them together. svcDir is the
// service's directory and manifestPath its manifest, for errors.
func expand(svcDir, manifestPath string, m *Manifest) error {
	trees := false
	for _, f := range m.Files {
		if f.Tree != "" {
			trees = true
		}
	}
	files := m.Renders()
	if trees {
		files = nil
		for i, f := range m.Files {
			if f.Tree == "" {
				files = append(files, f)
				continue
			}
			got, err := walkTree(svcDir, f)
			if err != nil {
				return fmt.Errorf("parsing %s: files[%d]: %w", manifestPath, i, err)
			}
			files = append(files, got...)
		}
		m.Expanded = files
	}
	err := CheckOutputs(func(yield func(string) bool) {
		for _, f := range files {
			if f.Each == "" && !yield(f.Output) {
				return
			}
		}
	})
	if err != nil {
		return fmt.Errorf("parsing %s: %w", manifestPath, err)
	}
	return nil
}

// walkTree is the files below one Tree entry, in path order.
func walkTree(svcDir string, f File) ([]File, error) {
	for _, p := range f.Exclude {
		if p == "" || strings.HasPrefix(p, "/") {
			return nil, fmt.Errorf("exclude %q: a pattern is relative to the tree", p)
		}
		if _, err := path.Match(strings.TrimSuffix(p, "/"), ""); err != nil {
			return nil, fmt.Errorf("exclude %q: %v", p, err)
		}
	}
	root := filepath.Join(svcDir, filepath.FromSlash(f.Tree))
	info, err := os.Lstat(root)
	if err != nil {
		return nil, fmt.Errorf("tree %s: %w", f.Tree, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("tree %s is a symbolic link; name the directory itself", f.Tree)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("tree %s is not a directory", f.Tree)
	}
	excluded := func(rel string, dir bool) bool {
		for _, p := range f.Exclude {
			if MatchExclude(p, rel, dir) {
				return true
			}
		}
		return false
	}
	var out []File
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == root {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if excluded(rel, d.IsDir()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("tree %s: %s is not a regular file; a tree holds files and directories only", f.Tree, rel)
		}
		src := path.Join(f.Tree, rel)
		if strings.HasSuffix(rel, TemplateSuffix) {
			out = append(out, File{Template: src, Output: path.Join(f.Output, strings.TrimSuffix(rel, TemplateSuffix))})
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		out = append(out, File{Copy: src, Output: path.Join(f.Output, rel), SourceExecutable: fi.Mode()&0o111 != 0})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("tree %s holds no file", f.Tree)
	}
	return out, nil
}

// foldPath is p as a filesystem that ignores case sees it: the one way
// outputs are compared for landing on one another.
func foldPath(p string) string { return strings.ToLower(p) }

// Encloses reports whether output is dir, or a directory above it, as a
// filesystem that ignores case sees them: a file there leaves no room for
// the directory.
func Encloses(output, dir string) bool {
	return strings.HasPrefix(foldPath(dir)+"/", foldPath(output)+"/")
}

// CheckOutputs refuses outputs that would land on one another: the same
// path, the same path but for case on a filesystem that ignores it, or a
// file where another output needs a directory.
func CheckOutputs(outputs iter.Seq[string]) error {
	byFold := map[string]string{}
	for output := range outputs {
		if err := CheckOutput(output); err != nil {
			return err
		}
		fold := foldPath(output)
		if other, ok := byFold[fold]; ok {
			if other == output {
				return fmt.Errorf("output %q is written twice", output)
			}
			return fmt.Errorf("outputs %q and %q differ only in case", other, output)
		}
		byFold[fold] = output
	}
	for _, p := range slices.Sorted(maps.Keys(byFold)) {
		for dir := path.Dir(p); dir != "."; dir = path.Dir(dir) {
			if file, ok := byFold[dir]; ok {
				return fmt.Errorf("output %q is a file, and %q needs it to be a directory", file, byFold[p])
			}
		}
	}
	return nil
}
