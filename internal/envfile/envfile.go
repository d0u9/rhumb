// Package envfile owns the format of a file that holds a program's environment:
// how one is written, and what is wrong with it. Programs that start a process
// from such a file each read quotes, $, \ and # their own way, so a file is
// parsed here and written out again in the one form they all read alike.
package envfile

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Var is one variable and its value, as the program is to get it.
type Var struct{ Name, Value string }

var name = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Parse reads the lines of a file: NAME=VALUE, with the value taken as it
// stands, or without the single quotes around the whole of it. A blank line and
// one that begins with # are left out. An error gives the number of the line and
// quotes nothing of it, its name neither: a line of a secret that was broken into
// several looks like one.
func Parse(data []byte) ([]Var, error) {
	var out []Var
	n := 0
	for raw := range bytes.Lines(data) {
		n++
		line := strings.TrimSuffix(string(raw), "\n")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		v, err := parseLine(line)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		out = append(out, v)
	}
	return out, nil
}

func parseLine(line string) (Var, error) {
	key, value, found := strings.Cut(line, "=")
	if !found || !name.MatchString(key) {
		return Var{}, errors.New("is not NAME=VALUE, with a name of letters, digits and _")
	}
	if !utf8.ValidString(value) || strings.ContainsFunc(value, unicode.IsControl) {
		return Var{}, errors.New("the value holds a control character")
	}
	switch {
	case value != strings.TrimSpace(value):
		return Var{}, errors.New("the value begins or ends with a space; write it between single quotes")
	case strings.HasPrefix(value, `"`):
		return Var{}, errors.New("the value begins with a double quote; write it as it is, or between single quotes")
	case strings.HasPrefix(value, "'"):
		if len(value) < 2 || !strings.HasSuffix(value, "'") {
			return Var{}, errors.New("the value begins with a single quote and does not end with one")
		}
		value = value[1 : len(value)-1]
	}
	return Var{Name: key, Value: value}, nil
}

var escapes = strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`)

// Encode writes vars in the form every reader takes alike: each value between
// double quotes, with \, " and $ escaped by a \.
func Encode(vars []Var) []byte {
	var out bytes.Buffer
	for _, v := range vars {
		fmt.Fprintf(&out, "%s=\"%s\"\n", v.Name, escapes.Replace(v.Value))
	}
	return out.Bytes()
}
