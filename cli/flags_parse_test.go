package cli

import (
	"io"
	"slices"
	"testing"
)

func command(t *testing.T, name string) Command {
	t.Helper()
	i := slices.IndexFunc(Commands, func(c Command) bool { return c.Name == name })
	if i < 0 {
		t.Fatalf("no command %q", name)
	}
	return Commands[i]
}

// TestParseArgs locks how each command splits its arguments into positional
// arguments and flags.
func TestParseArgs(t *testing.T) {
	for _, tc := range []struct {
		name, command string
		args, want    []string
		flags         map[string]string
	}{
		{"flags after positionals", "export", []string{"node:host-a", "--to", "out", "--overwrite"},
			[]string{"node:host-a"}, map[string]string{"to": "out", "overwrite": "true"}},
		{"short yes", "secret", []string{"sync", "-y"}, []string{"sync"}, map[string]string{"y": "true", "yes": "true"}},
		{"explicit false", "export", []string{"--yes=false", "x"}, []string{"x"}, map[string]string{"yes": "false"}},
		{"double dash", "export", []string{"--to", "-", "--", "--zip"}, []string{"--zip"}, map[string]string{"to": "-"}},
		{"migrate plan", "migrate", []string{"node", "--node", "from=a,to=b", "--apply"},
			[]string{"node"}, map[string]string{"node": "from=a,to=b", "apply": "true"}},
		{"no flags", "check", []string{"x"}, []string{"x"}, nil},
		{"deploy build", "deploy", []string{"build", "exp", "--to", "b", "--relabel", "--services", "s"},
			[]string{"build", "exp"}, map[string]string{"to": "b", "relabel": "true", "services": "s"}},
		{"deploy gc", "deploy", []string{"gc", "--yes", "--tool", "t"}, []string{"gc"}, map[string]string{"yes": "true", "tool": "t"}},
		{"deploy unknown", "deploy", []string{"other", "--x"}, []string{"other", "--x"}, nil},
		{"deploy bare", "deploy", nil, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args, flags, err := command(t, tc.command).parseArgs(tc.args, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(args, tc.want) {
				t.Errorf("args = %q, want %q", args, tc.want)
			}
			if len(flags) != len(tc.flags) {
				t.Errorf("flags = %v, want %v", flags, tc.flags)
			}
			for k, v := range tc.flags {
				if flags[k] != v {
					t.Errorf("flags = %v, want %v", flags, tc.flags)
				}
			}
		})
	}
}

func TestParseArgsRejects(t *testing.T) {
	for _, tc := range []struct {
		command string
		args    []string
	}{
		{"export", []string{"--nope"}},
		{"check", []string{"--anything"}},
		{"init", []string{"--yes"}},
		{"deploy", []string{"gc", "--to", "x"}},
		{"deploy", []string{"build", "--yes"}},
		{"secret", []string{"--yes=maybe"}},
	} {
		if _, _, err := command(t, tc.command).parseArgs(tc.args, io.Discard); err == nil {
			t.Errorf("%s %q: parsed, want an error", tc.command, tc.args)
		}
	}
}
