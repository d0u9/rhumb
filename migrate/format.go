package migrate

import (
	"bytes"
	"strings"
	"unicode/utf8"

	yaml "gopkg.in/yaml.v3"
)

// encodeMigrationYAML writes doc back over original. When the edit left the
// document's shape alone and only changed scalars — a rename, which is what
// most migrations are — each changed scalar is replaced where it stands, so
// indentation, blank lines, flow lists and quoting stay as they were written.
// Anything else is re-encoded at two spaces, which is the house indent.
func encodeMigrationYAML(original []byte, doc *yaml.Node) ([]byte, error) {
	var pristine yaml.Node
	if err := yaml.Unmarshal(original, &pristine); err == nil {
		var changes []scalarChange
		if sameYAMLShape(&pristine, doc, &changes) {
			if out, ok := patchYAMLScalars(original, changes); ok {
				return out, nil
			}
		}
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type scalarChange struct {
	line, column int
	from, to     string
	plain        bool
}

// sameYAMLShape reports whether a and b differ only in scalar values,
// collecting each one that does at a's position.
func sameYAMLShape(a, b *yaml.Node, changes *[]scalarChange) bool {
	if a.Kind != b.Kind || len(a.Content) != len(b.Content) {
		return false
	}
	if a.Kind == yaml.ScalarNode && a.Value != b.Value {
		if a.Tag != b.Tag || a.Style != b.Style {
			return false
		}
		*changes = append(*changes, scalarChange{line: a.Line, column: a.Column, from: a.Value, to: b.Value, plain: a.ShortTag() == "!!str" && a.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) == 0})
	}
	for i := range a.Content {
		if !sameYAMLShape(a.Content[i], b.Content[i], changes) {
			return false
		}
	}
	return true
}

// yamlIndicators are the characters that can make a plain scalar need
// quoting. A replacement introducing one its original did not have is not
// patched in place, since the original's quoting may not cover it.
const yamlIndicators = ":#,[]{}&*!|>'\"%@`"

func patchYAMLScalars(original []byte, changes []scalarChange) ([]byte, bool) {
	lines := strings.SplitAfter(string(original), "\n")
	// Right to left within a line, so earlier columns stay valid.
	for i := len(changes) - 1; i >= 0; i-- {
		for j := 0; j < i; j++ {
			if changes[j].line > changes[j+1].line || changes[j].line == changes[j+1].line && changes[j].column > changes[j+1].column {
				changes[j], changes[j+1] = changes[j+1], changes[j]
			}
		}
	}
	for i := len(changes) - 1; i >= 0; i-- {
		c := changes[i]
		if c.line < 1 || c.line > len(lines) || strings.ContainsAny(c.from, "\n\\") || strings.ContainsAny(c.to, "\n\\") {
			return nil, false
		}
		for _, r := range c.to {
			if strings.ContainsRune(yamlIndicators, r) && !strings.ContainsRune(c.from, r) {
				return nil, false
			}
		}
		if c.plain {
			var scalar yaml.Node
			if yaml.Unmarshal([]byte(c.to), &scalar) != nil || len(scalar.Content) != 1 ||
				scalar.Content[0].ShortTag() != "!!str" || scalar.Content[0].Value != c.to {
				return nil, false
			}
		}
		line := lines[c.line-1]
		off, ok := scalarTextOffset(line, c)
		if !ok {
			return nil, false
		}
		lines[c.line-1] = line[:off] + c.to + line[off+len(c.from):]
	}
	return []byte(strings.Join(lines, "")), true
}

func scalarTextOffset(line string, c scalarChange) (int, bool) {
	off := 0
	for n := 1; n < c.column; n++ {
		if off >= len(line) {
			return 0, false
		}
		_, size := utf8.DecodeRuneInString(line[off:])
		off += size
	}
	// A scalar's position can start at an explicit tag or an anchor.
	for off < len(line) && (line[off] == '!' || line[off] == '&') {
		end := strings.IndexAny(line[off:], " \t")
		if end < 0 {
			return 0, false
		}
		rest := line[off+end:]
		off = len(line) - len(strings.TrimLeft(rest, " \t"))
	}
	if off < len(line) && (line[off] == '"' || line[off] == '\'') {
		if strings.ContainsRune(c.from, rune(line[off])) || strings.ContainsRune(c.to, rune(line[off])) {
			return 0, false
		}
		off++
	}
	return off, strings.HasPrefix(line[off:], c.from)
}
