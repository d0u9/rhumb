package deploy

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"
)

func TestHostManagerBoundary(t *testing.T) {
	for _, name := range []string{"build.go", "describe.go", "gc.go"} {
		t.Run(name, func(t *testing.T) {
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
				for _, word := range []string{"systemd", "systemctl", "launchd", "launchctl", "linux", "darwin"} {
					if strings.Contains(strings.ToLower(value), word) {
						t.Errorf("%s: manager-specific literal contains %q", set.Position(lit.Pos()), word)
					}
				}
				return true
			})
		})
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
