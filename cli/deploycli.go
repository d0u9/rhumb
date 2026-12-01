package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/d0u9/rhumb/deploy"
)

func deployFlags(args []string, errOut io.Writer) ([]string, map[string]string, error) {
	if len(args) == 0 {
		return args, nil, nil
	}
	fs := flag.NewFlagSet("rhumb deploy "+args[0], flag.ContinueOnError)
	fs.SetOutput(errOut)
	rest := args[1:]
	switch args[0] {
	case "build":
		fs.String("to", "", "bundle directory to write")
		fs.String("platform", "", "target os/arch, this machine's by default")
		fs.String("bin", "", "bundle this program instead of what the source gives")
		fs.String("download", "", "when a release is downloaded: install, by ctl on the machine, or build, into the bundle; the node's download, else install, by default")
		fs.String("services", "", "directory of service definitions")
		fs.String("install-root", "", "where a Linux host bundle with no dir is installed, as <root>/<service>; "+deploy.DefaultInstallRoot+" by default")
		fs.Bool("relabel", false, "replace a bundle of the same instance built under another label prefix; not for a macOS bundle")
		fs.String("tool", "", "tool name for bundle ownership markers; rhumb by default")
		fs.String("label-prefix", "", "prefix of the service manager label, <prefix>.<node>.<instance>; "+deploy.DefaultLabelPrefix+" by default")
		rest = interleaved(fs, rest)
	case "gc":
		fs.String("tool", "", "tool name the bundles were built with; rhumb by default")
		fs.Bool("yes", false, "remove what is listed")
		fs.String("label-prefix", "", "label prefix the bundles were built with; "+deploy.DefaultLabelPrefix+" by default")
	default:
		return args, nil, nil
	}
	if err := fs.Parse(rest); err != nil {
		return nil, nil, err
	}
	flags := map[string]string{}
	fs.Visit(func(f *flag.Flag) { flags[f.Name] = f.Value.String() })
	return append([]string{args[0]}, fs.Args()...), flags, nil
}

func deployCommand(_ io.Reader, out io.Writer, args []string, flags map[string]string, _ Settings) error {
	if len(args) == 0 {
		return errors.New("usage: rhumb deploy build|gc")
	}
	switch args[0] {
	case "build":
		return deployBuild(out, args[1:], flags)
	case "gc":
		return deployGC(out, flags)
	}
	return fmt.Errorf("unknown deploy command %q", args[0])
}

func deployBuild(out io.Writer, args []string, flags map[string]string) error {
	to := flags["to"]
	opt := deploy.Options{
		Platform: flags["platform"], Binary: flags["bin"], Download: flags["download"],
		Services: flags["services"], InstallRoot: flags["install-root"], Relabel: flags["relabel"] == "true",
		Tool: flags["tool"], LabelPrefix: flags["label-prefix"],
	}
	if len(args) != 1 || to == "" {
		return errors.New("usage: rhumb deploy build <export-dir> --to <bundle>")
	}
	if err := deploy.Build(args[0], to, opt); err != nil {
		return err
	}
	fmt.Fprintf(out, "wrote %s; install with %s/ctl install\n", to, to)
	return nil
}

func deployGC(out io.Writer, flags map[string]string) error {
	tool, prefix, yes := flags["tool"], flags["label-prefix"], flags["yes"] == "true"
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	left, err := deploy.Leftovers(home, prefix, tool)
	if err != nil {
		return err
	}
	if len(left) == 0 {
		fmt.Fprintln(out, "nothing left behind")
		return nil
	}
	for _, l := range left {
		fmt.Fprintf(out, "%-7s %s (bundle %s is gone)\n", l.Kind, l.Path, l.Bundle)
		if yes {
			if err := l.Remove(); err != nil {
				return fmt.Errorf("%s: %w", l.Path, err)
			}
		}
	}
	if !yes {
		fmt.Fprintln(out, "run again with --yes to remove these")
	}
	return nil
}
