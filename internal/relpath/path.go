// Package relpath checks relative paths shared by exported and bundled files.
package relpath

import (
	"errors"
	"fmt"
	"iter"
	"maps"
	"path"
	"slices"
	"strings"
	"unicode/utf8"
)

// CheckPath validates one relative payload path.
func CheckPath(p string) error {
	if !utf8.ValidString(p) {
		return errors.New("output path is not UTF-8")
	}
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
	return nil
}

// foldPath is p as a filesystem that ignores case sees it: the one way
// outputs are compared for landing on one another.
func foldPath(p string) string { return strings.ToLower(p) }

// PathEncloses reports whether output is dir, or a directory above it, as a
// filesystem that ignores case sees them: a file there leaves no room for
// the directory.
func PathEncloses(output, dir string) bool {
	return strings.HasPrefix(foldPath(dir)+"/", foldPath(output)+"/")
}

// CheckFilePaths refuses outputs that would land on one another: the same
// path, the same path but for case on a filesystem that ignores it, or a
// file where another output needs a directory.
func CheckFilePaths(outputs iter.Seq[string], check func(string) error) error {
	byFold := map[string]string{}
	for output := range outputs {
		if err := check(output); err != nil {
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

// Tree records paths and implicit directories for a managed subtree.
type Tree map[string]treePath

type treePath struct {
	name      string
	directory bool
}

// Add reserves a path and its parents in a case-portable tree.
func (claims Tree) Add(name string, directory bool) error {
	for name != "." {
		entry := treePath{name, directory}
		fold := foldPath(name)
		if existing, ok := claims[fold]; ok {
			if existing != entry {
				return fmt.Errorf("paths conflict at %q and %q", existing.name, name)
			}
			return nil
		}
		claims[fold] = entry
		name = path.Dir(name)
		directory = true
	}
	return nil
}
