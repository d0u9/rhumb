package engine

import (
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/target"
)

// ExportKind is one kind of export: the directory it is published under, and
// how many of the kind an owner has. The kinds never share a directory,
// so one destination can hold all of them.
type ExportKind struct {
	dir string
	// count is how many things of this kind the owner has in the inventory.
	// It is nil for a kind that always keeps the name.
	count func(l Loaded, owner string) int
}

var (
	FileExport     = ExportKind{dir: "files"}
	BundleExport   = ExportKind{dir: "bundles", count: Loaded.bundleCount}
	ArtifactExport = ExportKind{dir: "artifacts", count: Loaded.artifactCount}
)

func (l Loaded) bundleCount(owner string) int {
	n := 0
	for _, t := range target.List(l.Resolved, l.Derived) {
		if t.Node == owner && t.Deploys() {
			n++
		}
	}
	return n
}

func (l Loaded) artifactCount(owner string) int {
	n, _ := l.Inv.NodeByID(owner)
	return len(n.Artifacts)
}

// Destinations maps owner-qualified paths, `<owner>/<name>` with a node or a
// person as the owner, to where an export publishes them, in source order.
// A directory that would be the only one at its level is left out: the owner
// when every path belongs to the same one, and the name when the owner has no
// other of this kind. The name follows the inventory and not the selection, so
// exporting one of several never lands on top of the others.
func (k ExportKind) Destinations(l Loaded, sources []string) []string {
	out := make([]string, len(sources))
	counts := map[string]int{}
	for i, source := range sources {
		out[i] = filepath.ToSlash(source)
		owner, _, _ := strings.Cut(out[i], "/")
		if _, seen := counts[owner]; !seen {
			counts[owner] = 0
			if k.count != nil {
				counts[owner] = k.count(l, owner)
			}
		}
	}
	for i, source := range out {
		owner, name, _ := strings.Cut(source, "/")
		if counts[owner] == 1 {
			name = ""
		}
		if len(counts) == 1 {
			owner = ""
		}
		out[i] = path.Join(k.dir, owner, name)
	}
	return out
}

// Place returns the files at the paths an export publishes them under. The
// files given keep theirs.
func (k ExportKind) Place(l Loaded, files []File) []File {
	sources := make([]string, len(files))
	for i, f := range files {
		sources[i] = f.Path
	}
	placed := slices.Clone(files)
	for i, dest := range k.Destinations(l, sources) {
		placed[i].Path = dest
	}
	return placed
}

// ExportFiles renders the instances at the paths a file export publishes.
// RenderAll keeps the owner-qualified paths that identify each file.
func (m Renderer) ExportFiles(instances []string) ([]File, error) {
	files, err := m.RenderAll(instances)
	if err != nil {
		return nil, err
	}
	return FileExport.Place(m.Data, files), nil
}
