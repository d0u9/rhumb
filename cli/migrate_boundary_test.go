package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateIsOnlyWiring(t *testing.T) {
	files, err := filepath.Glob("migrate*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		if file != "migratecli.go" {
			t.Errorf("migration business logic belongs in migrate: %s", file)
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if lines := strings.Count(string(data), "\n"); lines > 250 {
			t.Errorf("%s: %d lines; limit is 250", file, lines)
		}
	}
}
