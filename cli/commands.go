package cli

import (
	"flag"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

// Command is a CLI action and its command-line usage.
type Command struct {
	Name  string
	Usage string
	Run   func(in io.Reader, out io.Writer, args []string, flags Flags, s Settings) error

	options []commandFlag
	// subcommands, when set, are chosen by the first argument; each
	// declares its own flags.
	subcommands []Command
}

// commandFlag declares one flag. alias, when set, is a second name that
// sets the same flag.
type commandFlag struct {
	name, help string
	boolean    bool
	alias      string
}

// Flags holds the flags a command was given, by declared name.
type Flags map[string]string

// String returns the value given for name, or "" when it was not given.
func (f Flags) String(name string) string { return f[name] }

// Bool reports whether the boolean flag name was given as true.
func (f Flags) Bool(name string) bool { return f[name] == "true" }

// Commands is the ordered registry shared by the CLI and its callers.
var Commands = []Command{
	{Name: "check", Usage: "  check                        report every problem in the root and its secrets", Run: Check},
	{Name: "targets", Usage: "  targets                      list every target, grouped by node", Run: Targets},
	{Name: "export", Usage: "  export <selector>...         render targets into --to <dir>, --zip <file>, or --to -", Run: Export,
		options: []commandFlag{
			{"to", "write into this directory, or - for stdout", false, ""},
			{"zip", "write into this .zip", false, ""},
			{"format", "with --to -, yaml writes every file as one document", false, ""},
			{"overwrite", "replace files the destination already holds", true, ""},
			{"yes", "write without asking", true, "y"},
		}},
	{Name: "secret", Usage: `  secret sync [--yes]          generate the secrets the inventory implies
  secret mv <old> <new>        move a secret path after a rename`, Run: Secret,
		options: []commandFlag{{"yes", "generate without asking", true, "y"}}},
	{Name: "init", Usage: "  init [dir] [--gitignore]     write the scaffold a generator root starts from", Run: Init,
		options: []commandFlag{{"gitignore", "also write a .gitignore into the secrets root", true, ""}}},
	{Name: "dns", Usage: "  dns <network>                print backend-neutral DNS records as JSON", Run: DNS},
	{Name: "reservations", Usage: "  reservations <network>       print the address reservations a router should hold", Run: Reservations},
	{Name: "migrate", Usage: `  migrate node --node from=<old>,to=<new> [--network ...] [--apply --yes]
                               report, or apply, moving a node's workload to another node`, Run: Migrate,
		options: migrationCommandFlags()},
	{Name: "deploy", Usage: `  deploy build <export-dir> --to <bundle> [--platform os/arch] [--download build|install] [--bin file] [--services dir]
                               bundle one exported instance with its program and ctl
  deploy gc [--yes]            list, or remove, what deleted bundles left registered`, subcommands: deploySubcommands},
}

func migrationCommandFlags() []commandFlag {
	var flags []commandFlag
	for _, name := range []string{"node", "network", "instance", "route", "published", "host-edit", "scenario"} {
		flags = append(flags, commandFlag{name, "migration plan: " + name + " changes", false, ""})
	}
	return append(flags, commandFlag{"expected-inputs", "refuse to apply unless the inputs still have this digest", false, ""},
		commandFlag{"apply", "write the plan into the root", true, ""},
		commandFlag{"yes", "apply without asking", true, "y"})
}

// Execute parses command-line arguments and runs the command. Embedders with
// parsed arguments can call Run directly.
func (c Command) Execute(args []string, in io.Reader, out, errOut io.Writer, s Settings) error {
	args, flags, err := c.parseArgs(args, errOut)
	if err != nil {
		return err
	}
	if c.subcommands == nil {
		return c.Run(in, out, args, flags, s)
	}
	if sub, ok := c.subcommand(args); ok {
		return sub.Run(in, out, args[1:], flags, s)
	}
	names := make([]string, len(c.subcommands))
	for i, sub := range c.subcommands {
		names[i] = sub.Name
	}
	if len(args) == 0 {
		return fmt.Errorf("usage: rhumb %s %s", c.Name, strings.Join(names, "|"))
	}
	return fmt.Errorf("unknown %s command %q", c.Name, args[0])
}

// subcommand returns the subcommand the first argument names.
func (c Command) subcommand(args []string) (Command, bool) {
	if len(args) == 0 {
		return Command{}, false
	}
	i := slices.IndexFunc(c.subcommands, func(sub Command) bool { return sub.Name == args[0] })
	if i < 0 {
		return Command{}, false
	}
	return c.subcommands[i], true
}

// parseArgs splits a command's arguments into positional arguments and the
// flags it declares. A command with subcommands keeps the subcommand's name
// as the first positional argument.
func (c Command) parseArgs(args []string, errOut io.Writer) ([]string, Flags, error) {
	if c.subcommands != nil {
		sub, ok := c.subcommand(args)
		if !ok {
			return args, nil, nil
		}
		sub.Name = c.Name + " " + sub.Name
		rest, flags, err := sub.parseArgs(args[1:], errOut)
		return append([]string{args[0]}, rest...), flags, err
	}
	fs := flag.NewFlagSet("rhumb "+c.Name, flag.ContinueOnError)
	fs.SetOutput(errOut)
	flags := Flags{}
	for _, opt := range c.options {
		opt.register(fs, flags)
	}
	if err := fs.Parse(interleaved(fs, args)); err != nil {
		return nil, nil, err
	}
	fs.Visit(func(f *flag.Flag) {
		if !isBool(f) {
			flags[f.Name] = f.Value.String()
		}
	})
	return fs.Args(), flags, nil
}

// register declares opt, and its alias, on fs. A boolean records its value
// into flags as it is parsed; parseArgs collects the others afterwards.
func (opt commandFlag) register(fs *flag.FlagSet, flags Flags) {
	if !opt.boolean {
		fs.String(opt.name, "", opt.help)
		return
	}
	set := func(name string) func(string) error {
		return func(v string) error {
			b, err := strconv.ParseBool(v)
			flags[name], flags[opt.name] = strconv.FormatBool(b), strconv.FormatBool(b)
			return err
		}
	}
	fs.BoolFunc(opt.name, opt.help, set(opt.name))
	if opt.alias != "" {
		fs.BoolFunc(opt.alias, "same as --"+opt.name, set(opt.alias))
	}
}

// interleaved moves flags that follow positional arguments to the front, so
// `rhumb export '*' --to out` parses as a person would expect.
func interleaved(fs *flag.FlagSet, args []string) []string {
	var flagArgs, positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if len(a) > 1 && a[0] == '-' && a != "-" {
			flagArgs = append(flagArgs, a)
			name := a[1:]
			if name[0] == '-' {
				name = name[1:]
			}
			if f := fs.Lookup(name); f != nil && !isBool(f) && i+1 < len(args) {
				i++
				flagArgs = append(flagArgs, args[i])
			}
			continue
		}
		positional = append(positional, a)
	}
	return append(append(flagArgs, "--"), positional...)
}

func isBool(f *flag.Flag) bool {
	b, ok := f.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}
