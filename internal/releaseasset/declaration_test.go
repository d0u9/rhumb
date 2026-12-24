package releaseasset

import (
	"strings"
	"testing"
)

func TestCheckSource(t *testing.T) {
	sum := strings.Repeat("a1", 32)
	for _, tc := range []struct {
		name string
		a    ReleaseAsset
		want string
	}{
		{"a GitHub release", ReleaseAsset{GitHub: "o/r", Version: "1", Name: "a.tgz"}, ""},
		{"an address", ReleaseAsset{URL: "https://example.com/a.tar.gz", SHA256: sum}, ""},
		{"neither", ReleaseAsset{Name: "a.tgz"}, "or url and sha256"},
		{"both", ReleaseAsset{GitHub: "o/r", URL: "https://example.com/a.tgz", SHA256: sum}, "are of a GitHub release"},
		{"a name of its own", ReleaseAsset{URL: "https://example.com/get?file=a", Name: "a.tgz", SHA256: sum}, ""},
		{"no digest", ReleaseAsset{URL: "https://example.com/a.tgz"}, "64 hexadecimal digits"},
		{"no address", ReleaseAsset{SHA256: sum}, "is not an http or https address"},
		{"a file", ReleaseAsset{URL: "file:///a.tgz", SHA256: sum}, "is not an http or https address"},
		{"a password", ReleaseAsset{URL: "https://alice:x@example.com/a.tgz", SHA256: sum}, "holds a user or a password"},
		{"another form of archive", ReleaseAsset{URL: "https://example.com/a.zip", SHA256: sum}, "must be a .tar.gz or .tgz"},
	} {
		tc.a.Destination = "etc/a"
		if err := tc.a.Check(); (err == nil) != (tc.want == "") || err != nil && !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}
}
