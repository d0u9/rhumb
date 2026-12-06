package confgen

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadChecksEachSyntax(t *testing.T) {
	for _, tc := range []struct{ name, declaration, want string }{
		{"fixed placeholder", "files: [{template: t, output: '{key}.conf'}]", "without each"},
		{"empty each", "files: [{template: t, each: '', output: site.conf}]", "each must name"},
		{"null each", "files: [{template: t, each: null, output: site.conf}]", "each must name"},
		{"unknown field", "files: [{template: t, eaach: sites, output: site.conf}]", "field eaach"},
		{"single placeholder", "template: t\noutput: '{key}.conf'", "without each"},
		{"tree placeholder", "files: [{tree: b, output: '{key}'}]", "without each"},
		{"missing placeholder", "files: [{template: t, each: sites, output: site.conf}]", "exactly once"},
		{"double placeholder", "files: [{template: t, each: sites, output: '{key}/{key}.conf'}]", "exactly once"},
		{"tree with each", "files: [{tree: b, each: sites, output: '{key}'}]", "cannot be used with tree"},
		{"each without template", "files: [{each: sites, output: '{key}.conf'}]", "requires template"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, ServicesDir, "app")
			writeFile(t, filepath.Join(dir, ManifestFilename), "defaults: document\n"+tc.declaration+"\n")
			loaded, err := Load(root)
			if err != nil {
				t.Fatal(err)
			}
			if msg := problemMessage(loaded, loaded.Services[0].Dir, ManifestFilename); !strings.Contains(msg, tc.want) {
				t.Fatalf("problem = %q, want %q", msg, tc.want)
			}
		})
	}
}

func TestEachOutputPatterns(t *testing.T) {
	for _, tc := range []struct {
		output, entry string
		want          bool
	}{
		{"sites/{key}.conf", "sites/alpha.conf", true},
		{"sites/{key}.conf", "sites/", true},
		{"sites/{key}.conf", "sites/alpha.conf/", false},
		{"sites/{key}.conf", "sites/.alpha.conf", false},
		{"sites/{key}.conf", "sites/alpha/beta.conf", false},
		{"sites/{key}.conf", "sites/alpha.con", false},
		{"sites/site-{key}.d/conf/app.conf", "sites/site-alpha.d/", true},
		{"sites/site-{key}.d/conf/app.conf", "sites/site-alpha.d/conf/", true},
		{"sites/site-{key}.d/conf/app.conf", "sites/site-alpha.d/other/", false},
		{"sites/site-{key}.d/conf/app.conf", "sites/site-alpha/", false},
		{"{key}/app.conf", "alpha/", true},
	} {
		m := Manifest{Files: []File{{Each: "sites", Output: tc.output}}}
		if got := m.HasEachOutput(tc.entry); got != tc.want {
			t.Errorf("%q matching %q = %t, want %t", tc.output, tc.entry, got, tc.want)
		}
	}
}
