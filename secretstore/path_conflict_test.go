package secretstore_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/secretstore"
)

func TestPrincipalPathConflict(t *testing.T) {
	user := secretstore.Path{Instance: "host-b/gateway", Port: "web", Group: "home", Name: "host-a"}
	instance := secretstore.Path{Instance: user.Instance, Port: "web", Group: "home/host-a/agent", Name: "default"}
	if err := secretstore.PathConflicts([]secretstore.Path{user, instance}); err == nil ||
		!strings.Contains(err.Error(), user.String()) || !strings.Contains(err.Error(), instance.String()) {
		t.Fatalf("PathConflicts = %v, want both paths", err)
	}
	root := t.TempDir()
	writeSecretFile(t, root, user.String(), "synthetic-token")
	if res, err := secretstore.Sync(root, []secretstore.Path{instance}); err != nil || res.Err() == nil {
		t.Fatal("Sync accepted an existing file in place of a directory")
	}
	user.Name = "default"
	if err := secretstore.PathConflicts([]secretstore.Path{user, instance}); err != nil {
		t.Fatalf("credentials sharing a parent can coexist: %v", err)
	}
}

func TestPortablePathReservations(t *testing.T) {
	base := secretstore.Path{Instance: "host-b/gateway", Port: "web", Group: "Home", Name: "host-a"}
	tests := []struct {
		name, group, slot string
	}{
		{"different case", "home", "host-a"},
		{"file and parent differ in case", "home/host-a/agent", "default"},
		{"previous used as parent", "Home/host-a.previous/agent", "default"},
		{"previous used as current", "Home", "host-a.previous"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			other := base
			other.Group, other.Name = tt.group, tt.slot
			paths := []secretstore.Path{base, other}
			if err := secretstore.PathConflicts(paths); err == nil {
				t.Fatal("preflight accepted overlapping reservations")
			}
			root := t.TempDir()
			normal := base
			normal.Name = "safe"
			writeSecretFile(t, root, normal.String(), "example")
			res, err := secretstore.Sync(root, append(paths, normal))
			if err != nil || res.Err() == nil {
				t.Fatalf("Sync = %+v, %v, want structured conflict", res, err)
			}
			if len(res.Missing) != 2 || len(res.Orphaned) != 0 {
				t.Fatalf("Sync discarded the rest of the comparison: %+v", res)
			}
		})
	}
}

func TestHiddenSourceGroupTracksSecrets(t *testing.T) {
	p := secretstore.Path{Instance: "host-b/gateway", Port: "web", Group: ".home/host-a/agent", Name: "default"}
	root := t.TempDir()
	writeSecretFile(t, root, p.String(), "example")
	writeSecretFile(t, root, p.String()+secretstore.PreviousSuffix, "previous example")
	writeSecretFile(t, root, filepath.Join(filepath.Dir(p.String()), ".editor-file"), "example")
	previous, err := secretstore.PreviousModTimes(root)
	if err != nil || previous[filepath.ToSlash(p.String())].IsZero() {
		t.Fatalf("PreviousModTimes = %v, %v", previous, err)
	}
	res, err := secretstore.Sync(root, nil)
	if err != nil || len(res.Orphaned) != 1 || res.Orphaned[0] != p {
		t.Fatalf("Sync = %+v, %v, want only the former credential", res, err)
	}
}
