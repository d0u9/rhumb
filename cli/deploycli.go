package cli

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/d0u9/rhumb/deploy"
)

// NoServicesDir answers whoever still names a directory of host definitions.
const NoServicesDir = "host definitions are no longer read from a directory of their own: move <dir>/<service>.yaml to the host section of services/<service>/deploy.yaml, its assets and env_files to that file's top level, and the files of <dir>/<service>/ to services/<service>/bin/, then export again"

// NoInstallRoot answers whoever still says where bundles are installed as one is built.
const NoInstallRoot = "a build no longer says where a bundle is installed: write dirs.host in the node's file, as the directory that holds one for each service, and export again"

// deploySubcommands are the deploy commands and the flags each takes.
var deploySubcommands = []Command{
	{Name: "build", run: deployBuild, Options: []Option{
		{Name: "to", Help: "bundle directory to write"},
		{Name: "platform", Help: "target os/arch", Default: "the node's platform"},
		{Name: "go-toolchain", Help: "absolute path to the Go SDK executable for source builds"},
		{Name: "asset", Kind: KindList, Help: "replace a declared release asset with a local archive (name=path)"},
		{Name: "bin", Help: "bundle this program instead of what the source gives"},
		{Name: "download", Help: "when a release is downloaded: install, by ctl on the machine, or build, into the bundle", Default: "the node's download, else install"},
		{Name: "relabel", Help: "replace a bundle of the same instance built under another label prefix; not for a macOS bundle", Kind: KindBool},
		{Name: "tool", Help: "tool name for bundle ownership markers", Default: "rhumb"},
		{Name: "label-prefix", Help: "prefix of the service manager label, <prefix>.<node>.<instance>", Default: deploy.DefaultLabelPrefix},
	}, Removed: map[string]string{"services": NoServicesDir, "install-root": NoInstallRoot}},
	{Name: "gc", run: deployGC, Options: []Option{
		{Name: "tool", Help: "tool name the bundles were built with", Default: "rhumb"},
		{Name: "yes", Help: "remove what is listed", Kind: KindBool, Alias: "y"},
		{Name: "label-prefix", Help: "label prefix the bundles were built with", Default: deploy.DefaultLabelPrefix},
		{Name: "commands", Kind: KindList, Help: "also look for command links in this directory, a node's dirs.commands"},
	}},
}

// BundleOptions are the deploy options `deploy build` flags give over base.
// flags are deploy build's.
func BundleOptions(flags Flags, base deploy.Options) deploy.Options {
	opt := base
	if flags.Given("asset") {
		opt.Assets = flags.List("asset")
	}
	opt.Platform = cmp.Or(flags.String("platform"), opt.Platform)
	opt.GoToolchain = cmp.Or(flags.Path("go-toolchain"), opt.GoToolchain)
	opt.Binary = cmp.Or(flags.Path("bin"), opt.Binary)
	opt.Download = cmp.Or(flags.String("download"), opt.Download)
	opt.Relabel = flags.Bool("relabel")
	opt.Tool = cmp.Or(flags.String("tool"), opt.Tool)
	opt.LabelPrefix = cmp.Or(flags.String("label-prefix"), opt.LabelPrefix)
	return opt
}

// deployBuild runs `rhumb deploy build` over s.Deploy.
func deployBuild(_ io.Reader, out io.Writer, _ io.Writer, args []string, flags Flags, s Settings) error {
	to := flags.Path("to")
	opt := BundleOptions(flags, s.Deploy)
	if len(args) != 1 || to == "" {
		return errors.New("usage: rhumb deploy build <export-dir> --to <bundle>")
	}
	target, err := s.Target(to, true)
	if err != nil {
		return err
	}
	defer target.Close()
	dirs := []string{""}
	plan, err := target.Plan(dirs, deploy.IdentityFile, deploy.HostManagedFile)
	if err != nil {
		return err
	}
	ctx, stop := interruptible()
	defer stop()
	results, err := plan.PublishBundles(ctx, to, dirs, func(root string) ([]deploy.BuildResult, error) {
		return deploy.BuildAll([]deploy.BuildTarget{{Source: args[0], Destination: root}}, opt)
	})
	ReportBundleAssets(out, results)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "wrote %s; install with %s/ctl install\n", to, to)
	return nil
}

// ReportBundleAssets reports the resolved releases of successfully written bundles.
func ReportBundleAssets(out io.Writer, results []deploy.BuildResult) {
	for _, result := range results {
		for _, change := range result.Plan {
			fmt.Fprintf(out, "  %s: %s\n", result.Destination, change)
		}
		for _, asset := range result.Assets {
			fmt.Fprintf(out, "  %s: %s\n", result.Destination, asset.Reference(true))
		}
	}
}

// deployGC runs `rhumb deploy gc`. Each flag given replaces what s.Deploy
// gives.
func deployGC(_ io.Reader, out io.Writer, _ io.Writer, args []string, flags Flags, s Settings) error {
	if len(args) != 0 {
		return errors.New("deploy gc takes no arguments")
	}
	tool := cmp.Or(flags.String("tool"), s.Deploy.Tool)
	prefix := cmp.Or(flags.String("label-prefix"), s.Deploy.LabelPrefix)
	yes := flags.Bool("yes")
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	scan := deploy.Scan{Home: home, LabelPrefix: prefix, Tool: tool, Commands: flags.Paths("commands")}
	for _, dir := range scan.Commands {
		if !filepath.IsAbs(dir) {
			return fmt.Errorf("--commands %q is not an absolute path", dir)
		}
	}
	left, problem := scan.Leftovers()
	if len(left) == 0 {
		if problem != nil {
			return problem
		}
		fmt.Fprintf(out, "nothing left behind in %s\n", strings.Join(scan.Searched(), ", "))
		return nil
	}
	return errors.Join(problem, removeLeftovers(out, left, yes))
}

// removeLeftovers lists what gc found, and with yes removes what it may. One
// that fails stops none of the others.
func removeLeftovers(out io.Writer, left []deploy.Leftover, yes bool) error {
	var problem error
	removable := false
	for _, l := range left {
		fmt.Fprintf(out, "%-7s %s (bundle %s is gone)\n", l.Kind, l.Path, l.Bundle)
		if l.ByHand != "" {
			fmt.Fprintf(out, "gc does not remove it; run this as root:\n%s\n", l.ByHand)
			continue
		}
		removable = true
		if yes {
			if err := l.Remove(); err != nil {
				problem = errors.Join(problem, fmt.Errorf("%s: %w", l.Path, err))
			}
		}
	}
	if removable && !yes {
		fmt.Fprintln(out, "run again with --yes to remove what gc can")
	}
	return problem
}
