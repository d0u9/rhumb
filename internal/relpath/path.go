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
	"unicode"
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

// Fold is p as a filesystem that ignores case sees it: the one way paths
// are compared for landing on one another. Each rune becomes the smallest
// rune of its simple case-folding orbit, so a tree checked on a
// case-sensitive disk still fits a default macOS or Windows one.
func Fold(p string) string {
	return strings.Map(func(r rune) rune {
		lowest := r
		for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
			lowest = min(lowest, next)
		}
		return lowest
	}, p)
}

// Parents yields each directory above the slash-separated path p, nearest
// first, stopping before ".".
func Parents(p string) iter.Seq[string] {
	return func(yield func(string) bool) {
		for dir := path.Dir(p); dir != "." && dir != "/"; dir = path.Dir(dir) {
			if !yield(dir) {
				return
			}
		}
	}
}

// PathEncloses reports whether output is dir, or a directory above it, as a
// filesystem that ignores case sees them: a file there leaves no room for
// the directory.
func PathEncloses(output, dir string) bool {
	return strings.HasPrefix(Fold(dir)+"/", Fold(output)+"/")
}

// CollisionKind is how two paths land on one another.
type CollisionKind int

const (
	// Same is one path given twice.
	Same CollisionKind = iota
	// Case is two paths that differ only in case.
	Case
	// Blocks is a file where another path needs a directory.
	Blocks
)

// Collision is paths[I] and paths[J] landing on one another. For Blocks,
// paths[I] is the file and paths[J] needs it to be a directory.
type Collision struct {
	I, J int
	A, B string
	Kind CollisionKind
}

func (c Collision) Error() string {
	switch c.Kind {
	case Same:
		return fmt.Sprintf("output %q is written twice", c.B)
	case Case:
		return fmt.Sprintf("outputs %q and %q differ only in case", c.A, c.B)
	default:
		return fmt.Sprintf("output %q is a file, and %q needs it to be a directory", c.A, c.B)
	}
}

// Collisions lists every pair of slash-separated paths that would land on
// one another: repeats and case-only differences in input order, then each
// file blocking a directory, by folded path.
func Collisions(paths []string) []Collision {
	var out []Collision
	first := map[string]int{}
	for j, p := range paths {
		fold := Fold(p)
		i, ok := first[fold]
		if !ok {
			first[fold] = j
			continue
		}
		kind := Case
		if paths[i] == p {
			kind = Same
		}
		out = append(out, Collision{I: i, J: j, A: paths[i], B: p, Kind: kind})
	}
	for _, fold := range slices.Sorted(maps.Keys(first)) {
		for dir := range Parents(fold) {
			if i, ok := first[dir]; ok {
				j := first[fold]
				out = append(out, Collision{I: i, J: j, A: paths[i], B: paths[j], Kind: Blocks})
				break
			}
		}
	}
	return out
}

// CheckFilePaths checks each output, then refuses outputs that would land
// on one another; see Collisions.
func CheckFilePaths(outputs iter.Seq[string], check func(string) error) error {
	var paths []string
	for output := range outputs {
		if err := check(output); err != nil {
			return err
		}
		paths = append(paths, output)
	}
	if c := Collisions(paths); len(c) > 0 {
		return c[0]
	}
	return nil
}

// Tree records paths and implicit directories for a managed subtree.
type Tree map[string]treePath

type treePath struct {
	name      string
	directory bool
}

// AddFile claims a distinct file in a managed tree.
func (claims Tree) AddFile(name string) error {
	if err := CheckPath(name); err != nil {
		return err
	}
	if old, ok := claims[Fold(name)]; ok && old == (treePath{name, false}) {
		return fmt.Errorf("output %q is written twice", name)
	}
	return claims.Add(name, false)
}

// Add reserves a path and its parents in a case-portable tree.
func (claims Tree) Add(name string, directory bool) error {
	for name != "." {
		entry := treePath{name, directory}
		fold := Fold(name)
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
