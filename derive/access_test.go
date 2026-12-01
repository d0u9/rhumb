package derive

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAccessSources(t *testing.T) {
	model := accessFixture(t)
	want := map[string][]Source{
		"alice/default": {
			{Kind: SourceRouteUser, Name: "example-first"},
			{Kind: SourceRouteUser, Name: "example-second"},
		},
		"host-a/example-client": {
			{Kind: SourceDial, Name: "example-dial", From: "host-a/example-client"},
			{Kind: SourceRouteHop, Name: "example-chain", From: "host-a/example-client"},
		},
	}
	for a := range model.Accesses() {
		if a.Instance != "host-a/example-server" || a.Port != "web" {
			continue
		}
		id := a.Principal.ID
		if !slices.Equal(a.Sources, want[id]) {
			t.Errorf("%s sources = %+v, want %+v", id, a.Sources, want[id])
		}
		delete(want, id)
	}
	if len(want) != 0 {
		t.Errorf("missing access sources: %v", want)
	}
}

func TestUpstreamAccessRequiresMatchingRoute(t *testing.T) {
	model := accessFixture(t)
	edge, ok := model.EdgeOn("example-chain", "host-a/example-client")
	if !ok {
		t.Fatal("missing route edge")
	}
	if _, ok := model.UpstreamAccess(edge); !ok {
		t.Fatal("missing upstream access")
	}
	edge.Route = "example-other"
	if _, ok := model.UpstreamAccess(edge); ok {
		t.Fatal("found upstream access on an unrelated route")
	}
}

func TestOnlyGrantAppendsAccess(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	positions := token.NewFileSet()
	allowed := 0
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(positions, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			ast.Inspect(decl, func(node ast.Node) bool {
				if !appendsAccess(node) {
					return true
				}
				if !ok || !isModelGrant(fn) {
					t.Errorf("%s: only (*Model).grant may append to accesses", positions.Position(node.Pos()))
				} else {
					allowed++
				}
				return true
			})
		}
	}
	if allowed != 1 {
		t.Errorf("found %d appends to accesses in grant, want one", allowed)
	}
}

func appendsAccess(node ast.Node) bool {
	call, ok := node.(*ast.CallExpr)
	if !ok || len(call.Args) == 0 {
		return false
	}
	fn, ok := call.Fun.(*ast.Ident)
	if !ok || fn.Name != "append" {
		return false
	}
	field, ok := call.Args[0].(*ast.SelectorExpr)
	return ok && field.Sel.Name == "accesses"
}

func isModelGrant(fn *ast.FuncDecl) bool {
	if fn.Name.Name != "grant" || fn.Recv == nil || len(fn.Recv.List) != 1 {
		return false
	}
	receiver, ok := fn.Recv.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	name, ok := receiver.X.(*ast.Ident)
	return ok && name.Name == "Model"
}
