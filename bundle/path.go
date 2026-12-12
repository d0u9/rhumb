package bundle

import "github.com/d0u9/rhumb/internal/relpath"

// CheckFiles checks the paths a deployment will read from its export.
func (m Manifest) CheckFiles() error {
	return relpath.CheckFilePaths(func(yield func(string) bool) {
		for _, f := range m.Files {
			if !yield(f.Path) {
				return
			}
		}
	}, relpath.CheckPath)
}
