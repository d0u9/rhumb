package deploy

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Leftover is something an installed bundle registered outside itself that
// outlived the bundle: a service entry or a shim whose bundle directory is
// gone, because someone deleted it rather than running ./ctl uninstall.
type Leftover struct {
	Kind   string // "launchd" or "shim"
	Path   string
	Label  string // launchd only
	Bundle string
}

// Leftovers lists what gc would remove under home, looking for service
// entries under the label prefix bundles were built with (Options.
// LabelPrefix; DefaultLabelPrefix when empty). A shim is found by its
// mark for tool (DefaultTool when empty), whatever the prefix.
// A bundle counts as gone
// only when its parent directory is still there: a bundle on a disk that is
// not mounted looks gone too, and its service is not ours to remove.
func Leftovers(home, prefix, tool string) ([]Leftover, error) {
	prefix, err := labelPrefix(prefix)
	if err != nil {
		return nil, err
	}
	tool, err = toolName(tool)
	if err != nil {
		return nil, err
	}
	out, err := hostLeftovers(home, prefix, tool)
	if err != nil {
		return nil, err
	}
	mark := "# " + tool + "-bundle: "
	shims, err := os.ReadDir(filepath.Join(home, ".local", "bin"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, e := range shims {
		p := filepath.Join(home, ".local", "bin", e.Name())
		if bundle := shimBundle(p, mark); bundle != "" && gone(bundle) {
			out = append(out, Leftover{Kind: "shim", Path: p, Bundle: bundle})
		}
	}
	return out, nil
}

// Remove unregisters and deletes one leftover.
func (l Leftover) Remove() error {
	record, err := openRecord(l)
	if err != nil {
		return err
	}
	if err := removeHostLeftover(l); err != nil {
		return err
	}
	if record == "" {
		return os.Remove(l.Path)
	}
	return restoreRecord(record, l.Path)
}

// gone looks for the bundle's ctl rather than its directory: a manager creates
// the log paths it was given, so a deleted bundle whose service kept running
// comes back as an empty var/log.
func gone(bundle string) bool {
	if _, err := os.Stat(filepath.Join(bundle, "ctl")); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	_, err := os.Stat(filepath.Dir(bundle))
	return err == nil
}

// shimBundle is the bundle a shim names on its second line, and empty for
// any other file.
func shimBundle(path, mark string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for i := 0; i < 2 && s.Scan(); i++ {
		if b, ok := strings.CutPrefix(s.Text(), mark); ok {
			return b
		}
	}
	return ""
}
