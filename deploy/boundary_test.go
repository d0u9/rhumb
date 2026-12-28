package deploy

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/internal/hostprogram"
	"github.com/d0u9/rhumb/internal/platform"
)

// adapterFiles are the only files that may name a system, a service manager
// or a container runtime; every other file of the package is generic.
var adapterFiles = regexp.MustCompile(`^(systemd|launchd|docker|docker_shell|docker_confine|limits_(systemd|docker|cgroup)|system_paths|packages_[a-z]+)\.go$`)

var adapterWords = regexp.MustCompile(`(?i)docker|podman|macvlan|systemd|systemctl|launchd|launchctl|linux|darwin|selinux|os-release|/private/var|stat -[cf]`)

// A string or a control script of a generic file names none of them.
func TestAdapterBoundary(t *testing.T) {
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	embedded, err := filepath.Glob("*.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range embedded {
		checkAdapterWords(t, name, readString(t, name))
	}
	seen := 0
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") || adapterFiles.MatchString(name) {
			continue
		}
		seen++
		set := token.NewFileSet()
		file, err := parser.ParseFile(set, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			value, err := strconv.Unquote(lit.Value)
			if err != nil {
				t.Fatal(err)
			}
			checkAdapterWords(t, set.Position(lit.Pos()).String(), value)
			return true
		})
	}
	if seen == 0 {
		t.Fatal("no generic file found")
	}
}

func checkAdapterWords(t *testing.T, where, text string) {
	t.Helper()
	for line := range strings.Lines(text) {
		if word := adapterWords.FindString(line); word != "" {
			t.Errorf("%s: a generic file names %q: %s", where, word, strings.TrimSpace(line))
		}
	}
}

// oneOwner is what a single file of the package does in ctl for all the others.
var oneOwner = map[string]*regexp.Regexp{
	"caller_ctl.go":   regexp.MustCompile(`(SUDO|DOAS)_[A-Z]|\b(sudo|su|doas) -`),
	"docker_shell.go": regexp.MustCompile(`(?m)(^|\$\(|[|;&{!])\s*docker [a-z]`),
}

func TestCtlEffectsHaveOneOwner(t *testing.T) {
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for owner, does := range oneOwner {
		for _, name := range names {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			found := does.FindString(readString(t, name))
			if (found != "") != (name == owner) {
				t.Errorf("%s: found %q, which belongs in %s alone", name, found, owner)
			}
		}
	}
}

// The shell of a ctl comes from several files, and a function defined again replaces
// the first one everywhere.
func TestCtlFunctionsAreDefinedOnce(t *testing.T) {
	for name, ctl := range oneCtlOfEach(t) {
		defined := map[string]bool{}
		for _, m := range regexp.MustCompile(`(?m)^([a-z_]+)\(\)`).FindAllStringSubmatch(ctl, -1) {
			if defined[m[1]] {
				t.Errorf("%s: %s is defined twice", name, m[1])
			}
			defined[m[1]] = true
		}
	}
}

// Every name a node may write has its adapter, and no adapter lacks a name.
func TestEveryServiceManagerHasAnAdapter(t *testing.T) {
	if got := slices.Sorted(maps.Keys(hostManagers)); !slices.Equal(got, platform.ServiceManagers()) {
		t.Errorf("adapters %v, names %v", got, platform.ServiceManagers())
	}
}

func TestEveryPackageManagerHasAnAdapter(t *testing.T) {
	var got []string
	for _, m := range packageManagers {
		got = append(got, m.name)
	}
	if !slices.Equal(got, hostprogram.PackageManagers()) {
		t.Errorf("adapters %v, names %v", got, hostprogram.PackageManagers())
	}
}

func TestBundleRuntimeBoundary(t *testing.T) {
	for _, name := range []string{"build.go", "describe.go"} {
		t.Run(name, func(t *testing.T) {
			set := token.NewFileSet()
			file, err := parser.ParseFile(set, name, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(file, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "Container" {
					t.Errorf("%s: bundle runtime selection belongs in runtimeFor", set.Position(sel.Pos()))
				}
				return true
			})
		})
	}
}
