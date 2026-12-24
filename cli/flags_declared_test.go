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
	use := regexp.MustCompile(`\.(?:String|Path|Paths|Bool|List)\("([^"]+)"\)`)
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

// Every flag the usage text and a migration's report tell someone to write is
// one its command takes.
func TestFlagsNamedInTextAreDeclared(t *testing.T) {
	declared := func(c Command) map[string]bool {
		out := map[string]bool{"root": true, "secrets": true}
		for _, sub := range append([]Command{c}, c.subcommands...) {
			for _, o := range sub.Options {
				out[o.Name] = true
			}
		}
		return out
	}
	flag := regexp.MustCompile(`--([a-z][a-z-]+)`)
	for _, c := range Commands {
		for _, m := range flag.FindAllStringSubmatch(c.Usage, -1) {
			if !declared(c)[m[1]] {
				t.Errorf("the usage of %s names --%s, which it does not take", c.Name, m[1])
			}
		}
	}
	build := deploySubcommands[slices.IndexFunc(deploySubcommands, func(c Command) bool { return c.Name == "build" })]
	files, _ := filepath.Glob("../migrate/*.go")
	seen := 0
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.Lines(string(src)) {
			_, command, found := strings.Cut(line, "rhumb deploy build")
			if !found || strings.HasSuffix(f, "_test.go") {
				continue
			}
			command, _, _ = strings.Cut(command, `\nsudo`)
			for _, m := range flag.FindAllStringSubmatch(command, -1) {
				seen++
				if !declared(build)[m[1]] {
					t.Errorf("%s tells someone to write rhumb deploy build --%s, which it does not take", f, m[1])
				}
			}
		}
	}
	if seen == 0 {
		t.Error("no rhumb deploy build command found in migrate")
	}
}
