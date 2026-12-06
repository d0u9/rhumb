package confgen

import (
	"slices"
	"strings"
	"testing"
)

const partialsManifest = "auth: none\ndefaults: document\ntemplate: app.tmpl\noutput: app.txt\n"

// A service's partials are the template files of its partials directory,
// relative to the service as a template is, in name order.
func TestLoad_ListsPartials(t *testing.T) {
	r := treeRoot(t, partialsManifest, map[string]string{
		"app.tmpl":            "x",
		"partials/b.tmpl":     "",
		"partials/a.tmpl":     "",
		"templates/c.tmpl":    "",
		"partials-not/d.tmpl": "",
	})
	want := []string{"partials/a.tmpl", "partials/b.tmpl"}
	if got := r.Services[0].Partials; !slices.Equal(got, want) || len(r.Problems) != 0 {
		t.Fatalf("Partials = %q, problems %v; want %q", got, r.Problems, want)
	}
}

// The partials directory holds template files only: anything else is
// reported rather than skipped, and leaves the service invalid, so a
// template calling a define it was meant to hold is not reported too.
func TestLoad_RefusesWhatIsNotAPartial(t *testing.T) {
	for _, tc := range []struct{ file, want string }{
		{"partials/notes.txt", "a partial's name ends in .tmpl"},
		{"partials/sub/a.tmpl", "partials/ holds template files only"},
	} {
		r := treeRoot(t, partialsManifest, map[string]string{"app.tmpl": "x", tc.file: ""})
		if len(r.Problems) != 1 || !strings.Contains(r.Problems[0].Message, tc.want) || !r.Services[0].Invalid {
			t.Fatalf("%s: problems %v, partials %q; want %q", tc.file, r.Problems, r.Services[0].Partials, tc.want)
		}
	}
}

// A tree may not be the partials directory or below it: a partial is never
// written.
func TestLoad_TreeIsNotPartials(t *testing.T) {
	for _, tree := range []string{"partials", "partials/x"} {
		r := treeRoot(t, "auth: none\ndefaults: document\nfiles: [{tree: "+tree+"}]\n", map[string]string{"partials/x/a.tmpl": ""})
		if got := problemMessage(r, r.Services[0].Dir, ManifestFilename); !strings.Contains(got, "holds partials, which are never written") {
			t.Fatalf("tree %s: %q", tree, got)
		}
	}
}

// A partials directory that will not read leaves the service invalid, its
// problem naming the directory relative to the root.
func TestLoad_UnreadablePartials(t *testing.T) {
	r := treeRoot(t, partialsManifest, map[string]string{"app.tmpl": "x", "partials": "not a directory"})
	want := "services/app/partials: open: not a directory"
	if len(r.Problems) != 1 || r.Problems[0].Message != want || !r.Services[0].Invalid {
		t.Fatalf("problems %v, invalid %v; want %q", r.Problems, r.Services[0].Invalid, want)
	}
}
