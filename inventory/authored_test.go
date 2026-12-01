package inventory

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"slices"
	"strings"
	"testing"
)

// authoredOnly lists every inventory field no file writes directly. Each is
// parse bookkeeping or a normalised form of what a file says. A derived fact
// does not belong here: it lives in derive.Model. Growing this list is a
// design change; see AGENTS.md "Model integrity".
var authoredOnly = map[string]bool{
	"Credential.AccessWritten": true,
	"Program.ID":               true,
	"Program.Path":             true,
	"Node.Broken":              true,
	"Node.Group":               true,
	"Node.Instances":           true,
	"Node.Overrides":           true,
	"Override.ID":              true,
	"Override.Path":            true,
	"Process.Members":          true,
	"Process.Program":          true,
	"Node.Networks":            true,
	"Node.Path":                true,
	"Node.Reaches":             true,
	"Port.Names":               true,
	"Port.Published":           true,
	"Profile.AccessWritten":    true,
	"Route.Scope":              true,
	"User.AccessWritten":       true,
	// Known violations: derive fills these into authored data. Remove each
	// line with the change that moves its fact into derive.Model.
	"Program.DialsDerived":      true,
	"Instance.PrincipalDerived": true,
	// Known violations: Load computes these. Node.Processes is each
	// process's runtime gathered from its members; Override.Unpinnable is
	// what an override writes beyond what it may pin.
	"Node.Processes":      true,
	"Override.Unpinnable": true,
}

// rootFields lists every field of Root. Root is assembled by Load from
// several files rather than decoded from one, so its fields carry no yaml
// tag for the test above to read; each is listed here instead. A field
// holding a derived fact does not belong in Root.
var rootFields = map[string]bool{
	"Nodes": true, "Users": true, "UsersBroken": true, "Sets": true,
	"Routes": true, "RoutesBroken": true, "Links": true, "LinksBroken": true,
	"Networks": true, "Universal": true, "NetworksBroken": true,
	"NetworkInfo": true, "Hosts": true, "HostsBroken": true,
	"HostProblems": true, "Names": true, "NamesBroken": true,
}

func TestInventoryHoldsOnlyAuthoredData(t *testing.T) {
	set := token.NewFileSet()
	pkgs, err := parser.ParseDir(set, ".", func(fi os.FileInfo) bool { return !strings.HasSuffix(fi.Name(), "_test.go") }, 0)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, pkg := range pkgs {
		ast.Inspect(pkg, func(n ast.Node) bool {
			spec, ok := n.(*ast.TypeSpec)
			if !ok {
				return true
			}
			st, ok := spec.Type.(*ast.StructType)
			if !ok {
				return true
			}
			for _, f := range st.Fields.List {
				if spec.Name.Name == "Root" {
					for _, name := range f.Names {
						if !rootFields[name.Name] {
							t.Errorf("Root.%s is not on the list of Root fields: a derived fact belongs in derive.Model", name.Name)
						}
					}
					continue
				}
				if f.Tag == nil || !strings.Contains(f.Tag.Value, `yaml:"-"`) {
					continue
				}
				for _, name := range f.Names {
					found = append(found, spec.Name.Name+"."+name.Name)
				}
				if len(f.Names) == 0 {
					if embedded, ok := f.Type.(*ast.Ident); ok {
						found = append(found, spec.Name.Name+"."+embedded.Name)
					}
				}
			}
			return true
		})
	}
	slices.Sort(found)
	for _, f := range found {
		if !authoredOnly[f] {
			t.Errorf("%s is not written by any file: a derived fact belongs in derive.Model, not in inventory", f)
		}
	}
}
