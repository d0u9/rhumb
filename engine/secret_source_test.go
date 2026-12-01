package engine

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestEngineReadsSecretsThroughSource(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	positions := token.NewFileSet()
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(positions, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, imported := range file.Imports {
			if imported.Path.Value != `"github.com/d0u9/rhumb/secretstore"` {
				continue
			}
			name := "secretstore"
			if imported.Name != nil {
				name = imported.Name.Name
			}
			if name == "." {
				t.Errorf("%s: dot import of secretstore", positions.Position(imported.Pos()))
				continue
			}
			ast.Inspect(file, func(node ast.Node) bool {
				if sel, ok := node.(*ast.SelectorExpr); ok {
					if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == name &&
						slices.Contains([]string{"ReadValue", "ReadPrevious", "ReadSelf"}, sel.Sel.Name) {
						t.Errorf("%s: use SecretSource instead of %s", positions.Position(sel.Pos()), sel.Sel.Name)
					}
				}
				return true
			})
		}
	}
}
