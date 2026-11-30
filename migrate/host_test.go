package migrate

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/d0u9/rhumb/internal/testfixture"
)

func TestHostMigrationInputDigests(t *testing.T) {
	for _, operation := range []string{"create", "change", "delete"} {
		t.Run(operation, func(t *testing.T) {
			root, _ := testfixture.BuildExportableRoot(t)
			path := filepath.Join(root, "hosts.yaml")
			if operation != "create" {
				testfixture.WriteFile(t, path, "hosts: {}\n")
			}
			digests, err := migrationInputDigests(root)
			if err != nil {
				t.Fatal(err)
			}
			if operation == "delete" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			} else {
				testfixture.WriteFile(t, path, "# changed\nhosts: {}\n")
			}
			if err := checkMigrationInputDigests(root, digests); err == nil {
				t.Fatal("host mutation not detected")
			}
		})
	}
}
