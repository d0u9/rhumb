package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Command is a CLI action and its command-line usage.
type Command struct {
	Name  string
	Usage string
	// Options are the flags the command takes.
	Options []Option
	// Removed is each flag the command no longer takes, and what to do
	// instead.
	Removed map[string]string

	run func(in io.Reader, out, errOut io.Writer, args []string, flags Flags, s Settings) error
	// subcommands, when set, are chosen by the next argument; each declares
	// its own options.
	subcommands []Command
}

// Kind is what values a flag takes.
type Kind int

const (
	// KindString takes one value.
	KindString Kind = iota
	// KindBool is given or not, or set with --name=false.
	KindBool
	// KindList takes a value each time it is given.
	KindList
)

// Option declares one flag a command takes. Alias, when set, is a second
// name for it. Default, when set, says in words what the command uses when
// the flag is not given; an embedder with other defaults says its own.
type Option struct {
	Name, Help string
	Kind       Kind
	Alias      string
	Default    string
}

// Usage is the option's help with its default.
func (o Option) Usage() string {
	if o.Default == "" {
		return o.Help
	}
	return o.Help + "; " + o.Default + " by default"
}

// Values are flag values by flag name or alias, as a command line or an
// embedder gives them: one value, or one per occurrence of a list flag.
type Values map[string][]string

// Flags are a command's flag values, checked against its options. Reading a
// flag the command does not declare, or as another kind, panics: that is a
// bug in the command, not in its input.
type Flags struct {
	options []Option
	values  Values
}

// String returns the value given for name, or "".
func (f Flags) String(name string) string { return f.one(name, KindString) }

// Path returns the path given for name with a leading ~ expanded, or "".
func (f Flags) Path(name string) string { return expandHome(f.one(name, KindString)) }

// Bool reports whether the boolean flag name was given as true.
func (f Flags) Bool(name string) bool { return f.one(name, KindBool) == "true" }

// List returns every value given for name, in order.
func (f Flags) List(name string) []string {
	f.declared(name, KindList)
	return f.values[name]
}

// Paths is List of a flag whose values are paths, with a leading ~ expanded.
func (f Flags) Paths(name string) []string {
	var out []string
	for _, value := range f.List(name) {
		out = append(out, expandHome(value))
	}
	return out
}

// Given reports whether name was given at all, even with an empty value.
func (f Flags) Given(name string) bool {
	f.declaredAs(name, func(Option) bool { return true })
	_, ok := f.values[name]
	return ok
}

func (f Flags) one(name string, k Kind) string {
	f.declared(name, k)
	if v := f.values[name]; len(v) > 0 {
		return v[0]
	}
	return ""
}

func (f Flags) declared(name string, k Kind) {
	f.declaredAs(name, func(o Option) bool { return o.Kind == k })
}

func (f Flags) declaredAs(name string, kind func(Option) bool) {
	if !slices.ContainsFunc(f.options, func(o Option) bool { return o.Name == name && kind(o) }) {
		panic(fmt.Sprintf("flag --%s is read but not declared as that kind", name))
	}
}

// expandHome expands a leading ~, which a shell leaves alone in --to=~/dir.
func expandHome(path string) string {
	rest, ok := strings.CutPrefix(path, "~")
	if !ok || (rest != "" && rest[0] != '/') {
		return path
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, rest)
	}
	return path
}

// Commands is the ordered registry shared by the CLI and its callers.
var Commands = []Command{
	{Name: "defaults", Usage: "  defaults <service>           print service defaults as JSON", run: defaultsCommand},
	{Name: "check", Usage: "  check                        report every problem in the root and its secrets", run: checkCommand},
	{Name: "nodes", Usage: "  nodes --json [--node ID]     list declared nodes in ID order", run: nodesCommand, Options: []Option{
		{Name: "json", Kind: KindBool, Help: "write a nodes array with id, group, relative path, host and platform (required)"},
		{Name: "node", Help: "return only this node ID in the array"},
	}},
	{Name: "artifact", Usage: "  artifact export node:<id> <name> --to <dir> | --zip <file> [--overwrite] [--yes]", subcommands: []Command{
		{Name: "export", run: artifactExport, Options: exportOptions("write into this directory")},
	}},
	{Name: "targets", Usage: "  targets                      list every target, grouped by node", run: targetsCommand},
	{Name: "export", Usage: "  export <selector>...         render targets into --to <dir>, --zip <file>, or --to -", run: exportCommand,
		Options: exportOptions("write into this directory, or - for stdout", Option{Name: "format", Help: "with --to -, yaml writes every file as one document"})},
	{Name: "secret", Usage: `  secret sync [--yes]          generate the secrets the inventory implies
  secret mv <old> <new>        move a secret path after a rename`, subcommands: []Command{
		{Name: "sync", run: secretSync, Options: []Option{{Name: "yes", Help: "generate without asking", Kind: KindBool, Alias: "y"}}},
		{Name: "mv", run: secretMv},
	}},
	{Name: "init", Usage: "  init [dir] [--gitignore]     write the scaffold a generator root starts from", run: initCommand,
		Options: []Option{{Name: "gitignore", Help: "also write a .gitignore into the secrets root", Kind: KindBool}}},
	{Name: "dns", Usage: "  dns <network>                print backend-neutral DNS records as JSON", run: dnsCommand, Options: []Option{{Name: "domain", Help: "export only records owned by this DNS domain"}}},
	{Name: "reservations", Usage: "  reservations <network>       print the address reservations a router should hold", run: reservationsCommand},
	{Name: "migrate", Usage: `  migrate node --node from=<old>,to=<new> [--network ...] [--apply --yes]
                               report, or apply, moving a node's workload to another node`, subcommands: []Command{
		{Name: "node", run: migrateNode, Options: migrationOptions},
	}},
	{Name: "deploy", Usage: `  deploy build <export-dir> --to <bundle> [--platform os/arch] [--download build|install] [--bin file]
                               bundle one exported instance with its program and ctl
  deploy gc [--yes]            list, or remove, what deleted bundles left registered;
                               a systemd unit comes with a script for root instead`, subcommands: deploySubcommands},
}

var migrationOptions = []Option{
	{Name: "node", Help: "the node whose workload moves: from=<old>,to=<new>"},
	{Name: "network", Help: "a network rename, from=<old>,to=<new>; repeatable", Kind: KindList},
	{Name: "instance", Help: "an instance rename, from=<old>,to=<new>; repeatable", Kind: KindList},
	{Name: "route", Help: "a route rename, from=<old>,to=<new>; repeatable", Kind: KindList},
	{Name: "published", Help: "a published name change, instance=<id>,port=<name>,[from=<hostname>,]to=<hostname>; repeatable", Kind: KindList},
	{Name: "host-edit", Help: "host edits, as one JSON array"},
	{Name: "scenario", Help: "relocate or replace"},
	{Name: "apply", Help: "write the plan into the root", Kind: KindBool},
	{Name: "yes", Help: "apply without asking", Kind: KindBool, Alias: "y"},
}

// Lookup returns the command a path of names chooses, such as "deploy",
// "build". A subcommand's Name is its whole path.
func Lookup(path ...string) (Command, bool) {
	c := Command{subcommands: Commands}
	for _, name := range path {
		i := slices.IndexFunc(c.subcommands, func(sub Command) bool { return sub.Name == name })
		if i < 0 {
			return Command{}, false
		}
		sub := c.subcommands[i]
		sub.Name = strings.TrimPrefix(c.Name+" "+sub.Name, " ")
		c = sub
	}
	return c, len(path) > 0
}

// resolve splits args into the command they name and its own arguments. It
// stops at a command with subcommands when the next argument asks for help.
func resolve(args []string) (Command, []string, error) {
	if len(args) == 0 {
		return Command{}, nil, errors.New("no command given")
	}
	c, ok := Lookup(args[0])
	if !ok {
		return Command{}, nil, fmt.Errorf("unknown command %q", args[0])
	}
	path, args := args[:1], args[1:]
	for c.subcommands != nil {
		if len(args) > 0 && isHelp(args[0]) {
			return c, args, nil
		}
		if len(args) == 0 {
			var names []string
			for _, sub := range c.subcommands {
				names = append(names, sub.Name)
			}
			return Command{}, nil, fmt.Errorf("usage: rhumb %s %s", c.Name, strings.Join(names, "|"))
		}
		path = append(path, args[0])
		if c, ok = Lookup(path...); !ok {
			return Command{}, nil, fmt.Errorf("unknown %s command %q", strings.Join(path[:len(path)-1], " "), args[0])
		}
		args = args[1:]
	}
	return c, args, nil
}

func isHelp(arg string) bool {
	return arg == "-h" || arg == "-help" || arg == "--help"
}

// Execute runs the command args name, parsing its flags from the command
// line.
func Execute(args []string, in io.Reader, out, errOut io.Writer, s Settings) error {
	c, args, err := resolve(args)
	if err != nil {
		return err
	}
	if c.subcommands != nil {
		fmt.Fprintf(errOut, "Usage of rhumb %s:\n%s\n", c.Name, c.Usage)
		return flag.ErrHelp
	}
	values, args, err := c.parse(args, errOut)
	if err != nil {
		return err
	}
	return c.call(in, out, errOut, args, values, s)
}

// Call runs the command args name with flag values an embedder already
// holds, checked as a command line's would be.
func Call(in io.Reader, out, errOut io.Writer, args []string, values Values, s Settings) error {
	c, args, err := resolve(args)
	if err != nil {
		return err
	}
	if c.subcommands != nil {
		return fmt.Errorf("rhumb %s needs a subcommand", c.Name)
	}
	return c.call(in, out, errOut, args, values, s)
}

func (c Command) call(in io.Reader, out, errOut io.Writer, args []string, values Values, s Settings) error {
	flags, err := c.Flags(values)
	if err != nil {
		return err
	}
	return c.run(in, out, errOut, args, flags, s)
}

// Flags checks values against c's options: every name is declared, an
// alias becomes its option's name, a flag that is not a list has one
// value, and a boolean parses.
func (c Command) Flags(values Values) (Flags, error) {
	f := Flags{options: c.Options, values: Values{}}
	for _, name := range slices.Sorted(maps.Keys(values)) {
		i := slices.IndexFunc(c.Options, func(o Option) bool { return o.Name == name || (o.Alias != "" && o.Alias == name) })
		if i < 0 {
			return Flags{}, fmt.Errorf("rhumb %s takes no flag --%s", c.Name, name)
		}
		o, given := c.Options[i], values[name]
		if _, twice := f.values[o.Name]; twice {
			return Flags{}, fmt.Errorf("--%s given twice", o.Name)
		}
		if o.Kind != KindList && len(given) != 1 {
			return Flags{}, fmt.Errorf("--%s takes one value", o.Name)
		}
		if o.Kind == KindBool {
			b, err := strconv.ParseBool(given[0])
			if err != nil {
				return Flags{}, fmt.Errorf("--%s: %w", o.Name, err)
			}
			given = []string{strconv.FormatBool(b)}
		}
		f.values[o.Name] = given
	}
	return f, nil
}

// parse splits a command line into flag values and positional arguments.
func (c Command) parse(args []string, errOut io.Writer) (Values, []string, error) {
	fs := flag.NewFlagSet("rhumb "+c.Name, flag.ContinueOnError)
	fs.SetOutput(errOut)
	values := Values{}
	repeatable := map[string]bool{}
	for _, o := range c.Options {
		for _, name := range []string{o.Name, o.Alias} {
			if name == "" {
				continue
			}
			help := o.Usage()
			if name != o.Name {
				help = "same as --" + o.Name
			}
			switch o.Kind {
			case KindBool:
				fs.Bool(name, false, help)
			case KindList:
				repeatable[name] = true
				fs.Func(name, help, func(v string) error { values[name] = append(values[name], v); return nil })
			default:
				fs.String(name, "", help)
			}
		}
	}
	for name, instead := range c.Removed {
		fs.Func(name, "no longer taken", func(string) error { return errors.New(instead) })
	}
	ordered, err := interleaved(fs, args, repeatable)
	if err != nil {
		return nil, nil, err
	}
	if err := fs.Parse(ordered); err != nil {
		return nil, nil, err
	}
	fs.Visit(func(f *flag.Flag) {
		if _, list := values[f.Name]; !list {
			values[f.Name] = []string{f.Value.String()}
		}
	})
	return values, fs.Args(), nil
}

// interleaved moves flags that follow positional arguments to the front, so
// `rhumb export '*' --to out` parses as a person would expect.
func interleaved(fs *flag.FlagSet, args []string, repeatable map[string]bool) ([]string, error) {
	seen := map[string]bool{}
	var flagArgs, positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if len(a) > 1 && a[0] == '-' && a != "-" {
			flagArgs = append(flagArgs, a)
			name, _, inline := strings.Cut(strings.TrimPrefix(a[1:], "-"), "=")
			f := fs.Lookup(name)
			if f == nil {
				continue
			}
			if seen[name] && !repeatable[name] {
				return nil, fmt.Errorf("--%s takes one value", name)
			}
			seen[name] = true
			if !inline && !isBool(f) {
				if i+1 == len(args) {
					// Let flag report the missing value before adding the separator.
					return flagArgs, nil
				}
				i++
				flagArgs = append(flagArgs, args[i])
			}
			continue
		}
		positional = append(positional, a)
	}
	return append(append(flagArgs, "--"), positional...), nil
}

func isBool(f *flag.Flag) bool {
	b, ok := f.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}

func exportOptions(to string, extra ...Option) []Option {
	return slices.Concat([]Option{{Name: "to", Help: to}, {Name: "zip", Help: "write into this .zip"}}, extra, []Option{
		{Name: "overwrite", Help: "replace files the destination already holds", Kind: KindBool},
		{Name: "yes", Help: "write without asking", Kind: KindBool, Alias: "y"},
	})
}
