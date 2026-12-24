package cli

import (
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// parseLine runs a command line through the steps Execute takes before it
// runs the command.
func parseLine(args []string) ([]string, Flags, error) {
	c, args, err := resolve(args)
	if err != nil {
		return nil, Flags{}, err
	}
	values, args, err := c.parse(args, io.Discard)
	if err != nil {
		return nil, Flags{}, err
	}
	flags, err := c.Flags(values)
	return args, flags, err
}

func TestRemovedFlagSaysWhatToDo(t *testing.T) {
	_, _, err := parseLine([]string{"deploy", "build", "exp", "--to", "b", "--services", "defs"})
	if err == nil || !strings.Contains(err.Error(), NoServicesDir) {
		t.Errorf("got %v", err)
	}
}

// TestParseLine checks how a command line becomes positional arguments and
// flag values.
func TestParseLine(t *testing.T) {
	for _, tc := range []struct {
		name       string
		args, want []string
		flags      Values
	}{
		{"flags after positionals", []string{"export", "node:host-a", "--to", "out", "--overwrite"},
			[]string{"node:host-a"}, Values{"to": {"out"}, "overwrite": {"true"}}},
		{"short yes", []string{"secret", "sync", "-y"}, nil, Values{"yes": {"true"}}},
		{"explicit false", []string{"export", "--yes=false", "x"}, []string{"x"}, Values{"yes": {"false"}}},
		{"double dash", []string{"export", "--to", "-", "--", "--zip"}, []string{"--zip"}, Values{"to": {"-"}}},
		{"migrate plan", []string{"migrate", "node", "--node", "from=a,to=b", "--apply"},
			nil, Values{"node": {"from=a,to=b"}, "apply": {"true"}}},
		{"repeated list", []string{"migrate", "node", "--network", "from=a,to=b", "--network", "from=c,to=d"},
			nil, Values{"network": {"from=a,to=b", "from=c,to=d"}}},
		{"no flags", []string{"check", "x"}, []string{"x"}, Values{}},
		{"deploy build", []string{"deploy", "build", "exp", "--to", "b", "--relabel"},
			[]string{"exp"}, Values{"to": {"b"}, "relabel": {"true"}}},
		{"deploy gc", []string{"deploy", "gc", "-y", "--tool", "t"}, nil, Values{"yes": {"true"}, "tool": {"t"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args, flags, err := parseLine(tc.args)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(args, tc.want) {
				t.Errorf("args = %q, want %q", args, tc.want)
			}
			if !maps.EqualFunc(flags.values, tc.flags, slices.Equal) {
				t.Errorf("flags = %v, want %v", flags.values, tc.flags)
			}
		})
	}
}

func TestParseLineRejects(t *testing.T) {
	for _, args := range [][]string{
		{"export", "--nope"},
		{"check", "--anything"},
		{"init", "--yes"},
		{"deploy", "gc", "--to", "x"},
		{"deploy", "build", "--yes"},
		{"deploy", "other"},
		{"deploy"},
		{"secret", "sync", "--yes=maybe"},
		{"secret", "mv", "--yes"},
		{"export", "-y", "--yes"},
	} {
		if _, _, err := parseLine(args); err == nil {
			t.Errorf("%q: parsed, want an error", args)
		}
	}
}

// TestCallChecksValues covers an embedder's values: they are checked as a
// command line's would be.
func TestCallChecksValues(t *testing.T) {
	for _, tc := range []struct {
		args   []string
		values Values
		want   string
	}{
		{[]string{"init"}, Values{"secrets": {"x"}}, "takes no flag --secrets"},
		{[]string{"export"}, Values{"to": {"a", "b"}}, "takes one value"},
		{[]string{"export"}, Values{"yes": {"maybe"}}, "--yes"},
		{[]string{"export"}, Values{"yes": {"true"}, "y": {"true"}}, "given twice"},
		{[]string{"deploy"}, nil, "usage: rhumb deploy build|gc"},
		{[]string{"secret", "rm"}, nil, `unknown secret command "rm"`},
	} {
		err := Call(nil, io.Discard, io.Discard, tc.args, tc.values, Settings{})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Call(%q, %v) = %v, want %q", tc.args, tc.values, err, tc.want)
		}
	}
}

func TestFlagsPanicOnUndeclaredRead(t *testing.T) {
	c, _ := Lookup("export")
	flags, err := c.Flags(nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, read := range map[string]func(){
		"undeclared":     func() { flags.String("apply") },
		"bool as string": func() { flags.String("yes") },
		"string as list": func() { flags.List("to") },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: read without a panic", name)
				}
			}()
			read()
		}()
	}
}

func TestFlagsPathExpandsHome(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	c, _ := Lookup("export")
	for given, want := range map[string]string{
		"~/out": filepath.Join(home, "out"), "~": home, "~bob/out": "~bob/out", "out": "out", "": "",
	} {
		flags, err := c.Flags(Values{"to": {given}})
		if err != nil {
			t.Fatal(err)
		}
		if got := flags.Path("to"); got != want {
			t.Errorf("Path(%q) = %q, want %q", given, got, want)
		}
	}
}
