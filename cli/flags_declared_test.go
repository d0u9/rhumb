package cli

import (
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// TestFlagsReadAreDeclared fails when a command reads a flag that no
// command declares, which the command line could then never set, or
// declares a flag that nothing reads.
func TestFlagsReadAreDeclared(t *testing.T) {
	declared := map[string]bool{}
	var walk func([]Command)
	walk = func(cs []Command) {
		for _, c := range cs {
			for _, o := range c.Options {
				declared[o.Name] = true
			}
			walk(c.subcommands)
		}
	}
	walk(Commands)

	read := map[string]bool{}
	use := regexp.MustCompile(`\.(?:String|Path|Bool|List)\("([^"]+)"\)`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range use.FindAllStringSubmatch(string(src), -1) {
			read[m[1]] = true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(read)) {
		if !declared[name] {
			t.Errorf("flag %q is read but no command declares it", name)
		}
	}
	for name := range declared {
		if !read[name] {
			t.Errorf("flag %q is declared but nothing reads it", name)
		}
	}
}
