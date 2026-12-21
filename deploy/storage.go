package deploy

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/bundle"
)

// StorageWarnings lists declared dependencies a copy of the runtime tree misses.
func StorageWarnings(m bundle.Manifest) []string {
	c := m.Container
	if c == nil {
		return nil
	}
	var warnings []string
	if c.Compose != "" {
		warnings = append(warnings, "Custom Compose file: verify all storage manually")
	}
	for _, name := range slices.Sorted(maps.Keys(c.Volumes)) {
		warnings = append(warnings, fmt.Sprintf("Named volume: %s -> %s", name, c.Volumes[name]))
	}
	root := path.Join(c.Dir, bundle.RuntimeDir)
	for _, file := range m.Files {
		if path.IsAbs(file.Place) && !strings.HasPrefix(path.Clean(file.Place), root+"/") {
			warnings = append(warnings, "External file: "+file.Place)
		}
	}
	for _, mount := range c.Mounts {
		source := path.Clean(mount.Source)
		if mount.External || source == root || strings.HasPrefix(source, root+"/") {
			continue
		}
		kind := "Writable external mount"
		if mount.ReadOnly {
			kind = "Read-only external dependency"
		}
		warnings = append(warnings, fmt.Sprintf("%s: %s -> %s", kind, mount.Source, mount.Target))
	}
	return warnings
}

func storageScript(m bundle.Manifest) string {
	return strings.NewReplacer("@runtime@", shQuote(bundle.RuntimeDir), "@warnings@", shQuote(strings.Join(StorageWarnings(m), "\n"))).Replace(storageConfirmation)
}

// confirm_storage takes the instance directory, extra warnings, the approval
// flag and the verb. Only install looks for links: data can hold millions of
// files, and directories only the program's user may read.
const storageConfirmation = `
# escaping_links lists links below $1 that lead out of the instance $2.
escaping_links() (
 home=$(cd "$2" && pwd -P) || exit 1
 { find "$1" -type l -print 2>/dev/null || :; } | while IFS= read -r link; do
    target=$(readlink "$link") || continue
    case "$target" in /*) ;; *) target=${link%/*}/$target ;; esac
    dir=$(cd "${target%/*}/" 2>/dev/null && pwd -P) || dir=
    case "$dir/" in "$home/"*) ;; *) printf '%s\n' "$link" ;; esac
 done
)
confirm_storage() (
 root=$1/@runtime@
 warnings=@warnings@
 extra=${2:-}
 links=
 if [ -L "$root" ]; then
    links="$root"
 elif [ "${4:-}" = install ] && [ -d "$root" ]; then
    links=$(escaping_links "$root" "$1") || exit 1
 fi
 [ -n "$warnings$extra$links" ] || exit 0
 {
    echo 'WARNING: Copying the runtime directory may omit data or dependencies.'
    [ -z "$warnings" ] || printf '%s\n' "$warnings"
    [ -z "$extra" ] || printf '%s\n' "$extra"
    [ -z "$links" ] || printf 'Verify symbolic link targets before migration:\n%s\n' "$links"
    if [ "${3:-}" = --accept-external-storage ]; then exit 0; fi
    if [ ! -t 0 ]; then
        echo 'Non-interactive install requires --accept-external-storage.' >&2
        exit 1
    fi
    printf 'Continue? [y/N] '
 } >&2
 IFS= read -r answer || exit 1
 case "$answer" in y|Y|yes|YES|Yes) ;; *) exit 1 ;; esac
)
`

// runtimeLinkWarnings checks the local destination without following links.
// A remote build sees only staged metadata. Install checks the live tree.
func runtimeLinkWarnings(dst string) []string {
	root := filepath.Join(dst, bundle.RuntimeDir)
	home, _ := filepath.EvalSymlinks(dst)
	var warnings []string
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if name == root && errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if entry.Type()&fs.ModeSymlink != 0 && !leadsInside(home, name) {
			warnings = append(warnings, "Verify symbolic link target: "+name)
		}
		return nil
	})
	if err != nil {
		warnings = append(warnings, "Cannot verify runtime links: "+err.Error())
	}
	return warnings
}

// leadsInside reports whether a link resolves to a place below home.
func leadsInside(home, link string) bool {
	target, err := filepath.EvalSymlinks(link)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(home, target)
	return err == nil && filepath.IsLocal(rel)
}
