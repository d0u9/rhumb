package migrate

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// migrate names a YAML key through inventory.YAMLKey, which reads it from
// the field's yaml tag, so a renamed tag cannot leave an edit writing the
// old key. A string literal key fails here.
func TestYAMLKeysComeFromInventoryTags(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	set := token.NewFileSet()
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(set, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) < 2 {
				return true
			}
			fn, ok := call.Fun.(*ast.Ident)
			if !ok || fn.Name != "migrationMap" && fn.Name != "migrationSetField" {
				return true
			}
			if lit, ok := call.Args[1].(*ast.BasicLit); ok && lit.Kind == token.STRING {
				t.Errorf("%s: %s names the key %s; use inventory.YAMLKey", set.Position(lit.Pos()), fn.Name, lit.Value)
			}
			return true
		})
	}
}
