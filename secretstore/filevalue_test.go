package secretstore

import "testing"

func TestFileValueDropsCommentsAfterTheFirstLine(t *testing.T) {
	cases := map[string]struct{ file, want string }{
		"empty":                {"", ""},
		"no newline":           {"value", "value"},
		"trailing newline":     {"value\n", "value"},
		"first line is value":  {"#value\n", "#value"},
		"comment":              {"value\n# note\n", "value"},
		"blank before comment": {"value\n\n# note\n", "value"},
		"hash value, comment":  {"#value\n# note", "#value"},
		"multi-line value":     {"a\nb\n# note\nc\n", "a\nb\nc"},
		"hash inside a line":   {"a#b\nc # d\n", "a#b\nc # d"},
	}
	for name, c := range cases {
		if got := fileValue([]byte(c.file)); got != c.want {
			t.Errorf("%s: fileValue(%q) = %q, want %q", name, c.file, got, c.want)
		}
	}
}
