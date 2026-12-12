// Command rhumb renders a generator root: every instance's configuration,
// the files that deploy it, and the manifest a deployment tool reads.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/d0u9/rhumb/cli"
)

func usage(out io.Writer) {
	fmt.Fprint(out, "usage: rhumb [--root dir] [--secrets dir] <command> [flags] [args]\n\ncommands:\n")
	for _, command := range cli.Commands {
		fmt.Fprintln(out, command.Usage)
	}
	fmt.Fprint(out, "\n--root and --secrets default to $RHUMB_ROOT and $RHUMB_SECRETS.\n")
}

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "rhumb:", err)
		var problems cli.ErrProblems
		if errors.As(err, &problems) {
			os.Exit(1)
		}
		os.Exit(2)
	}
}

func run(args []string, in io.Reader, out, errOut io.Writer) error {
	global := flag.NewFlagSet("rhumb", flag.ContinueOnError)
	global.SetOutput(errOut)
	global.Usage = func() { usage(errOut) }
	s := cli.Settings{}
	global.StringVar(&s.Root, "root", os.Getenv("RHUMB_ROOT"), "generator root")
	global.StringVar(&s.Secrets, "secrets", os.Getenv("RHUMB_SECRETS"), "secrets root")
	s.Deploy.GoToolchain = os.Getenv("RHUMB_GO_TOOLCHAIN")
	if err := global.Parse(args); err != nil {
		return err
	}
	rest := global.Args()
	if len(rest) == 0 {
		global.Usage()
		return errors.New("no command given")
	}
	if _, ok := cli.Lookup(rest[0]); !ok {
		global.Usage()
		return fmt.Errorf("unknown command %q", rest[0])
	}
	return cli.Execute(rest, in, out, errOut, s)
}
