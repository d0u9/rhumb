package shape_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestInstanceKindsDoNotDependOnServiceSentinels(t *testing.T) {
	root := filepath.Join("..", "..")
	files := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && (outsideCheckout(root, path) || path == filepath.Join(root, "inventory")) {
			return filepath.SkipDir
		}
		if entry.IsDir() || filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		// Bundle manifests check that their required service name is present.
		if path == filepath.Join(root, "bundle", "manifest.go") {
			return nil
		}
		f, err := parser.ParseFile(files, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			b, ok := n.(*ast.BinaryExpr)
			if ok && (b.Op == token.EQL || b.Op == token.NEQ || b.Op == token.GTR || b.Op == token.GEQ || b.Op == token.LSS || b.Op == token.LEQ) &&
				(serviceComparedToEmpty(b.X, b.Y) || serviceComparedToEmpty(b.Y, b.X) ||
					serviceLengthCompared(b.X) || serviceLengthCompared(b.Y)) {
				t.Errorf("%s: use the inventory kind instead of comparing Service to an empty string", files.Position(b.Pos()))
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// outsideCheckout reports a directory below root that holds no file of this
// checkout: Git's own, and the worktrees of other branches.
func outsideCheckout(root, dir string) bool {
	return filepath.Base(dir) == ".git" || dir == filepath.Join(root, ".claude", "worktrees")
}

func isService(expr ast.Expr) bool {
	selector, ok := ast.Unparen(expr).(*ast.SelectorExpr)
	return ok && selector.Sel.Name == "Service"
}

// serviceLengthCompared matches len(x.Service), which asks the same
// question as comparing it to "".
func serviceLengthCompared(expr ast.Expr) bool {
	call, ok := ast.Unparen(expr).(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return false
	}
	fn, ok := call.Fun.(*ast.Ident)
	return ok && fn.Name == "len" && isService(call.Args[0])
}

func serviceComparedToEmpty(field, value ast.Expr) bool {
	if !isService(field) {
		return false
	}
	literal, ok := ast.Unparen(value).(*ast.BasicLit)
	if !ok || literal.Kind != token.STRING {
		return false
	}
	text, err := strconv.Unquote(literal.Value)
	return err == nil && text == ""
}
