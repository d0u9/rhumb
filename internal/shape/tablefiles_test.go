package shape_test

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/inventory"
)

// TableFiles is the one list of top-level inventory files: every constant
// in inventory/inventory.go whose name ends in Filename is on it. A table
// file named any other way, or declared elsewhere, is not seen here.
func TestTableFilesNameEveryFilenameConstant(t *testing.T) {
	path := filepath.Join("..", "..", "inventory", "inventory.go")
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			vs := spec.(*ast.ValueSpec)
			for i, name := range vs.Names {
				if !strings.HasSuffix(name.Name, "Filename") {
					continue
				}
				value, err := filenameValue(vs, i)
				if err != nil {
					t.Fatalf("%s: %v", name.Name, err)
				}
				if !slices.Contains(inventory.TableFiles, value) {
					t.Errorf("%s (%s) is not in TableFiles", name.Name, value)
				}
			}
		}
	}
}

// filenameValue is the string literal spec gives its i-th name.
func filenameValue(spec *ast.ValueSpec, i int) (string, error) {
	if i >= len(spec.Values) {
		return "", errors.New("no value of its own")
	}
	lit, ok := spec.Values[i].(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", errors.New("value is not a string literal")
	}
	return strconv.Unquote(lit.Value)
}
