package shape_test

import (
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

const maxFunctionLines = 80

// These functions may only shrink. Delete an entry when it fits the limit.
var lengthAllowlist = map[string]int{
	"migrate.(*migrationReport).writeProcedure": 205,
	"migrate.plan":                         190,
	"cli.Export":                           141,
	"migrate.Apply":                        128,
	"inventory.checkHostMappings":          123,
	"migrate.(*migrationYAML).patchRoutes": 109,
	"migrate.applyMigrationEdits":          107,
	"engine.(Renderer).manifestFor":        104,
	"confgen.(Docker).check":               94,
	"engine.(Renderer).principalsFor":      90,
	"cli.Secret":                           89,
	"migrate.migrationAlreadyApplied":      88,
	"confgen.loadManifest":                 87,
	"migrate.compareMigrationTargets":      86,
}

// Flat table functions are exempt. Each entry must give its reason.
var flatTables = map[string]string{}

func TestFunctionLength(t *testing.T) {
	files := token.NewFileSet()
	seen := map[string]bool{}
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && entry.Name() == ".git" {
			return filepath.SkipDir
		}
		if entry.IsDir() || filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(files, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			name := functionName(t, files, file.Name.Name, fn)
			seen[name] = true
			checkFunctionLength(t, name, files.Position(fn.Pos()), files.Position(fn.Body.Rbrace).Line)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for name := range lengthAllowlist {
		if !seen[name] {
			t.Errorf("%s no longer exists; remove it from lengthAllowlist", name)
		}
	}
	for name := range flatTables {
		if !seen[name] {
			t.Errorf("%s no longer exists; remove it from flatTables", name)
		}
	}
}

func checkFunctionLength(t *testing.T, name string, start token.Position, end int) {
	t.Helper()
	lines := end - start.Line + 1
	if reason, ok := flatTables[name]; ok {
		if strings.TrimSpace(reason) == "" || lines <= maxFunctionLines || lengthAllowlist[name] != 0 {
			t.Errorf("%s: invalid flatTables exception for %s (%d lines)", start, name, lines)
		}
		return
	}
	limit, allowed := lengthAllowlist[name]
	if allowed && lines <= maxFunctionLines {
		t.Errorf("%s: %s is %d lines; remove it from lengthAllowlist", start, name, lines)
	}
	if !allowed {
		limit = maxFunctionLines
	}
	if lines > limit {
		t.Errorf("%s: %s is %d lines, limit %d", start, name, lines, limit)
	}
}

func functionName(t *testing.T, files *token.FileSet, pkg string, fn *ast.FuncDecl) string {
	t.Helper()
	if fn.Recv == nil {
		return pkg + "." + fn.Name.Name
	}
	var receiver strings.Builder
	if err := format.Node(&receiver, files, fn.Recv.List[0].Type); err != nil {
		t.Fatal(err)
	}
	return pkg + ".(" + receiver.String() + ")." + fn.Name.Name
}
