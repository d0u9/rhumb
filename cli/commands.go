package cli

import (
	"flag"
	"io"
	"strconv"
)

// Command is a CLI action and its command-line usage.
type Command struct {
	Name  string
	Usage string
	Run   func(in io.Reader, out io.Writer, args []string, flags map[string]string, s Settings) error

	options []commandFlag
	parse   func([]string, io.Writer) ([]string, map[string]string, error)
}

type commandFlag struct {
	name, help string
	boolean    bool
}

// Commands is the ordered registry shared by the CLI and its callers.
var Commands = []Command{
	{Name: "check", Usage: "  check                        report every problem in the root and its secrets", Run: Check, parse: noFlags},
	{Name: "targets", Usage: "  targets                      list every target, grouped by node", Run: Targets, parse: noFlags},
	{Name: "export", Usage: "  export <selector>...         render targets into --to <dir>, --zip <file>, or --to -", Run: Export,
		options: []commandFlag{
			{"to", "write into this directory, or - for stdout", false},
			{"zip", "write into this .zip", false},
			{"format", "with --to -, yaml writes every file as one document", false},
			{"overwrite", "replace files the destination already holds", true},
			{"yes", "write without asking", true}, {"y", "same as --yes", true},
		}},
	{Name: "secret", Usage: `  secret sync [--yes]          generate the secrets the inventory implies
  secret mv <old> <new>        move a secret path after a rename`, Run: Secret,
		options: []commandFlag{{"yes", "generate without asking", true}, {"y", "same as --yes", true}}},
	{Name: "init", Usage: "  init [dir] [--gitignore]     write the scaffold a generator root starts from", Run: Init,
		options: []commandFlag{{"gitignore", "also write a .gitignore into the secrets root", true}}},
	{Name: "dns", Usage: "  dns <network>                print backend-neutral DNS records as JSON", Run: DNS},
	{Name: "reservations", Usage: "  reservations <network>       print the address reservations a router should hold", Run: Reservations},
	{Name: "migrate", Usage: `  migrate node --node from=<old>,to=<new> [--network ...] [--apply --yes]
                               report, or apply, moving a node's workload to another node`, Run: Migrate,
		options: migrationCommandFlags()},
	{Name: "deploy", Usage: `  deploy build <export-dir> --to <bundle> [--platform os/arch] [--download build|install] [--bin file] [--services dir]
                               bundle one exported instance with its program and ctl
  deploy gc [--yes]            list, or remove, what deleted bundles left registered`, Run: deployCommand, parse: deployFlags},
}

// noFlags passes arguments through unread, for a command that takes none.
func noFlags(args []string, _ io.Writer) ([]string, map[string]string, error) {
	return args, nil, nil
}

func migrationCommandFlags() []commandFlag {
	var flags []commandFlag
	for _, name := range []string{"node", "network", "instance", "route", "published", "scenario"} {
		flags = append(flags, commandFlag{name, "migration plan: " + name + " changes", false})
	}
	return append(flags, commandFlag{"apply", "write the plan into the root", true},
		commandFlag{"yes", "apply without asking", true}, commandFlag{"y", "same as --yes", true})
}

// Execute parses command-line arguments and runs the command. Embedders with
// parsed arguments can call Run directly.
func (c Command) Execute(args []string, in io.Reader, out, errOut io.Writer, s Settings) error {
	args, flags, err := c.parseArgs(args, errOut)
	if err != nil {
		return err
	}
	return c.Run(in, out, args, flags, s)
}

// parseArgs splits a command's arguments into positional arguments and the
// flags it declares.
func (c Command) parseArgs(args []string, errOut io.Writer) ([]string, map[string]string, error) {
	if c.parse != nil {
		return c.parse(args, errOut)
	}
	return c.parseOptions(args, errOut)
}

func (c Command) parseOptions(args []string, errOut io.Writer) ([]string, map[string]string, error) {
	fs := flag.NewFlagSet("rhumb "+c.Name, flag.ContinueOnError)
	fs.SetOutput(errOut)
	flags := map[string]string{}
	for _, opt := range c.options {
		if opt.boolean {
			fs.BoolFunc(opt.name, opt.help, func(v string) error {
				b, err := strconv.ParseBool(v)
				flags[opt.name] = strconv.FormatBool(b)
				return err
			})
		} else {
			fs.Func(opt.name, opt.help, func(v string) error { flags[opt.name] = v; return nil })
		}
	}
	if err := fs.Parse(interleaved(fs, args)); err != nil {
		return nil, nil, err
	}
	if flags["y"] == "true" {
		flags["yes"] = "true"
	}
	return fs.Args(), flags, nil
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
	return append(flagArgs, positional...)
}

func isBool(f *flag.Flag) bool {
	b, ok := f.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}
