package validate_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/internal/golden"
	"github.com/d0u9/rhumb/validate"
)

// Each model rule computes what it reads, so running them in reverse finds
// the same problems. A rule that relied on an earlier one filling shared
// state would find nothing here.
func TestModelRulesDoNotDependOnOrder(t *testing.T) {
	roots := golden.Roots(t)
	entries, err := os.ReadDir(filepath.Join("testdata", "roots"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		roots[entry.Name()] = filepath.Join("testdata", "roots", entry.Name())
	}
	for name, root := range roots {
		l, err := engine.Load(root)
		if err != nil {
			continue
		}
		in := engine.CheckInput(l)
		forward, reversed := messages(validate.CheckModelRulesForTest(in)), messages(validate.CheckModelRulesReversedForTest(in))
		if !slices.Equal(forward, reversed) {
			t.Errorf("%s: rules in reverse found %v, want %v", name, reversed, forward)
		}
	}
}

func messages(issues []validate.Issue) []string {
	out := make([]string, len(issues))
	for i, issue := range issues {
		out[i] = issue.Message
	}
	slices.Sort(out)
	return out
}
