package deploy

import (
	"bufio"
	"cmp"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Leftover is something an installed bundle registered outside itself that
// outlived the bundle: a service entry or a shim whose bundle directory is
// gone, because someone deleted it rather than running ./ctl uninstall.
type Leftover struct {
	Kind   string // a service manager's name, or "shim"
	Path   string
	Label  string // a service entry's only
	Bundle string
	// ByHand is the shell script, for root, that removes an entry gc does not
	// remove itself; empty when Remove does.
	ByHand string
}

// Scan is where leftovers are looked for, and whose.
type Scan struct {
	// Root is the machine's root directory, "/" when empty.
	Root string
	Home string
	// LabelPrefix is the one bundles were built with (Options.LabelPrefix;
	// DefaultLabelPrefix when empty): service entries are found under it.
	LabelPrefix string
	// Tool is the one that built the bundles (DefaultTool when empty):
	// every entry carries its mark. A shim is found by it whatever the prefix.
	Tool string
	// Commands are more directories to look for command links in, for a machine whose
	// node writes dirs.commands.
	Commands []string
}

func (s Scan) root() string { return cmp.Or(s.Root, "/") }

// mark begins the line that names the bundle in a shim and in a unit.
func (s Scan) mark() string { return "# " + s.Tool + "-bundle: " }

// shims is every directory of command links, the one below the home first.
func (s Scan) shims() []string {
	return append([]string{filepath.Join(s.Home, strings.TrimPrefix(homeCommands, "~/"))}, s.Commands...)
}

// Searched is every directory Leftovers looks in.
func (s Scan) Searched() []string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(hostManagers)) {
		out = append(out, hostManagers[name].searched(s))
	}
	return append(out, s.shims()...)
}

// Leftovers lists what gc would remove. A bundle counts as gone only when its
// parent directory is still there: a bundle on a disk that is not mounted
// looks gone too, and its service is not ours to remove. An entry that cannot be
// read hides no other: what was found comes with the error.
func (s Scan) Leftovers() ([]Leftover, error) {
	var err error
	if s.LabelPrefix, err = labelPrefix(s.LabelPrefix); err != nil {
		return nil, err
	}
	if s.Tool, err = toolName(s.Tool); err != nil {
		return nil, err
	}
	var out []Leftover
	var problems []error
	for _, name := range slices.Sorted(maps.Keys(hostManagers)) {
		found, err := hostManagers[name].leftovers(s)
		out, problems = append(out, found...), append(problems, err)
	}
	for _, dir := range s.shims() {
		found, err := s.shimsIn(dir)
		out, problems = append(out, found...), append(problems, err)
	}
	return out, errors.Join(problems...)
}

func (s Scan) shimsIn(dir string) ([]Leftover, error) {
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var out []Leftover
	var problems []error
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		bundle, err := markedBundle(p, s.mark())
		problems = append(problems, err)
		if bundle != "" && gone(bundle) {
			out = append(out, Leftover{Kind: "shim", Path: p, Bundle: bundle})
		}
	}
	return out, errors.Join(problems...)
}

// Remove unregisters and deletes one leftover.
func (l Leftover) Remove() error {
	if l.ByHand != "" {
		return errors.New("gc does not remove it: run its commands as root")
	}
	record, err := openRecord(l)
	if err != nil {
		return err
	}
	if mgr, ok := hostManagers[l.Kind]; ok {
		if err := mgr.unregister(l); err != nil {
			return err
		}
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

// openEntry opens a file ctl may have written. For anything else, a broken link
// or a directory, it returns neither a file nor an error.
func openEntry(path string) (*os.File, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) || err == nil && !info.Mode().IsRegular() {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return os.Open(path)
}

// markedBundle is the bundle that a file names behind mark on one of its first
// two lines, and empty for any other file.
func markedBundle(path, mark string) (string, error) {
	f, err := openEntry(path)
	if f == nil {
		return "", err
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for i := 0; i < 2 && s.Scan(); i++ {
		if b, ok := strings.CutPrefix(s.Text(), mark); ok {
			return b, nil
		}
	}
	if err := s.Err(); err != nil && !errors.Is(err, bufio.ErrTooLong) {
		return "", err
	}
	return "", nil
}
