package migrate

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/internal/testfixture"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

func TestMigrationSecretCopyRetriesAfterPartialFailure(t *testing.T) {
	root := t.TempDir()
	first, second := []byte("first secret\n"), []byte("second secret\n")
	testfixture.WriteFile(t, filepath.Join(root, "old-one", "self", "key"), string(first))
	testfixture.WriteFile(t, filepath.Join(root, "old-two", "self", "key"), string(second))
	testfixture.WriteFile(t, filepath.Join(root, "new-two"), "blocks directory")
	copies := []migrationSecretCopy{
		{from: "old-one/self/key", to: "new-one/self/key", digest: sha256.Sum256(first)},
		{from: "old-two/self/key", to: "new-two/self/key", digest: sha256.Sum256(second)},
	}
	if err := applyMigrationSecretCopies(root, copies); err == nil {
		t.Fatal("expected second copy to fail")
	}
	newFirst, err := os.ReadFile(filepath.Join(root, "new-one", "self", "key"))
	if err != nil || !bytes.Equal(newFirst, first) {
		t.Fatal("first verified copy was lost")
	}
	if err := os.Remove(filepath.Join(root, "new-two")); err != nil {
		t.Fatal(err)
	}
	if err := applyMigrationSecretCopies(root, copies); err != nil {
		t.Fatalf("retry: %v", err)
	}
	for _, pair := range []struct {
		name string
		want []byte
	}{{"old-one/self/key", first}, {"new-one/self/key", first}, {"old-two/self/key", second}, {"new-two/self/key", second}} {
		data, err := os.ReadFile(filepath.Join(root, pair.name))
		if err != nil || !bytes.Equal(data, pair.want) {
			t.Fatalf("wrong bytes in %s: %v", pair.name, err)
		}
	}
}

func TestMigrationApplyRestoresAfterSecondReplacementFails(t *testing.T) {
	root, secrets := testfixture.BuildExportableRoot(t)
	var before, after engine.Loaded
	var changes []resolve.Change
	err := plan(io.Discard, Options{Root: root, Secrets: secrets, Node: Rename{"srv", "srv08"}, Networks: []Rename{{"internet", "wan"}}, Hosts: []HostChange{{Kind: "endpoint", Network: "internet", From: "203.0.113.10", To: "203.0.113.8"}}}, false, func(old, next engine.Loaded, renamed []resolve.Change) bool {
		before, after, changes = old, next, renamed
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	edits, err := buildMigrationEdits(root, before, after, changes, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(edits) < 2 {
		t.Fatalf("need two files, got %d", len(edits))
	}
	calls := 0
	backupDir, err := applyMigrationEdits(root, edits, after, func(from, to string) error {
		calls++
		if calls == 2 {
			return errors.New("injected replacement failure")
		}
		return os.Rename(from, to)
	})
	if err == nil || !strings.Contains(err.Error(), "injected replacement failure") || backupDir == "" {
		t.Fatalf("backup %q, err %v", backupDir, err)
	}
	for _, edit := range edits {
		got, readErr := os.ReadFile(filepath.Join(root, edit.path))
		if readErr != nil || !bytes.Equal(got, edit.original) {
			t.Errorf("%s was not restored: %v", edit.path, readErr)
		}
	}
	if calls != 2 {
		t.Fatal(fmt.Sprintf("replacement calls = %d", calls))
	}
}

func TestMigrationApplyRestoresAfterPostWriteMismatch(t *testing.T) {
	root, secrets := testfixture.BuildExportableRoot(t)
	var before, after engine.Loaded
	var changes []resolve.Change
	err := plan(io.Discard, Options{Root: root, Secrets: secrets, Node: Rename{"srv", "srv08"}}, false, func(old, next engine.Loaded, renamed []resolve.Change) bool {
		before, after, changes = old, next, renamed
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	edits, err := buildMigrationEdits(root, before, after, changes, nil)
	if err != nil {
		t.Fatal(err)
	}
	incorrect := after
	copyOf := *after.Inv
	copyOf.Nodes = append([]inventory.Node(nil), after.Inv.Nodes...)
	copyOf.Nodes[0].ID = "unexpected"
	incorrect.Inv = &copyOf
	_, err = applyMigrationEdits(root, edits, incorrect, os.Rename)
	if err == nil || !strings.Contains(err.Error(), "differs from the validated plan") {
		t.Fatalf("error = %v", err)
	}
	for _, edit := range edits {
		got, readErr := os.ReadFile(filepath.Join(root, edit.path))
		if readErr != nil || !bytes.Equal(got, edit.original) {
			t.Errorf("%s was not restored: %v", edit.path, readErr)
		}
	}
}
