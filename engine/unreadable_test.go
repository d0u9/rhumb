package engine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/inventory"
)

// A table file that will not parse stops Load before resolving: deriving from
// the tables that are left would report what is missing as its own errors.
func TestLoadRefusesUnreadableTableFile(t *testing.T) {
	for _, file := range inventory.TableFiles {
		t.Run(file, func(t *testing.T) {
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, file), []byte("x: [\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := Load(root)
			var unreadable Unreadable
			if !errors.As(err, &unreadable) || len(unreadable.Problems) != 1 || unreadable.Problems[0].File != file {
				t.Fatalf("Load = %v, want Unreadable naming %s", err, file)
			}
			if line := err.Error(); !strings.HasPrefix(line, file+": yaml:") || strings.Contains(line, root) {
				t.Errorf("Load = %q, want %s named once, relative to the root", line, file)
			}
		})
	}
}

// hosts.yaml is reported before names.yaml: names resolve against hosts.
func TestUnreadableReportsHostsBeforeNames(t *testing.T) {
	root := t.TempDir()
	for _, file := range []string{inventory.NamesFilename, inventory.HostsFilename} {
		if err := os.WriteFile(filepath.Join(root, file), []byte("x: [\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_, err := Load(root)
	var unreadable Unreadable
	if !errors.As(err, &unreadable) || len(unreadable.Problems) != 2 ||
		unreadable.Problems[0].File != inventory.HostsFilename || unreadable.Problems[1].File != inventory.NamesFilename {
		t.Fatalf("Load = %v, want hosts.yaml then names.yaml", err)
	}
}
