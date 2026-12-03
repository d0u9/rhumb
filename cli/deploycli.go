package cli

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/d0u9/rhumb/deploy"
)

// deploySubcommands are the deploy commands and the flags each takes.
var deploySubcommands = []Command{
	{Name: "build", Run: deployBuild, options: []commandFlag{
		{"to", "bundle directory to write", false, ""},
		{"platform", "target os/arch, this machine's by default", false, ""},
		{"bin", "bundle this program instead of what the source gives", false, ""},
		{"download", "when a release is downloaded: install, by ctl on the machine, or build, into the bundle; the node's download, else install, by default", false, ""},
		{"services", "directory of service definitions", false, ""},
		{"install-root", "where a Linux host bundle with no dir is installed, as <root>/<service>; " + deploy.DefaultInstallRoot + " by default", false, ""},
		{"relabel", "replace a bundle of the same instance built under another label prefix; not for a macOS bundle", true, ""},
		{"tool", "tool name for bundle ownership markers; rhumb by default", false, ""},
		{"label-prefix", "prefix of the service manager label, <prefix>.<node>.<instance>; " + deploy.DefaultLabelPrefix + " by default", false, ""},
	}},
	{Name: "gc", Run: deployGC, options: []commandFlag{
		{"tool", "tool name the bundles were built with; rhumb by default", false, ""},
		{"yes", "remove what is listed", true, ""},
		{"label-prefix", "label prefix the bundles were built with; " + deploy.DefaultLabelPrefix + " by default", false, ""},
	}},
}

func deployBuild(_ io.Reader, out io.Writer, args []string, flags Flags, _ Settings) error {
	to := flags.String("to")
	opt := deploy.Options{
		Platform: flags.String("platform"), Binary: flags.String("bin"), Download: flags.String("download"),
		Services: flags.String("services"), InstallRoot: flags.String("install-root"), Relabel: flags.Bool("relabel"),
		Tool: flags.String("tool"), LabelPrefix: flags.String("label-prefix"),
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

func deployGC(_ io.Reader, out io.Writer, _ []string, flags Flags, _ Settings) error {
	tool, prefix, yes := flags.String("tool"), flags.String("label-prefix"), flags.Bool("yes")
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
