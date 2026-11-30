package deploy

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/d0u9/rhumb/bundle"
)

// Options are the choices Build leaves to its caller.
type Options struct {
	// Platform is the target's GOOS/GOARCH, this machine's when empty.
	Platform string
	// Services is the directory of service definitions; rhumb has none.
	Services string
	// Binary is a local program to bundle instead of what the source
	// would give, for a machine with no network or a build of one's own.
	Binary string
	// Download says when a release is downloaded: DownloadInstall by ctl
	// install on the machine, which keeps the bundle small and needs the
	// machine online, or DownloadBuild into the bundle. Empty is what the
	// manifest's node says, and DownloadInstall when it says nothing.
	Download string
	// InstallRoot is the installation root for managers that copy bundles
	// by default: <InstallRoot>/<service>, DefaultInstallRoot when empty.
	// Other managers keep a bundle where unpacked unless its manifest says dir.
	InstallRoot string
	// LabelPrefix begins the name the service manager knows an instance
	// by, <LabelPrefix>.<node>.<instance>; DefaultLabelPrefix when empty.
	LabelPrefix string
	// Tool identifies the caller in ctl comments, shim markers and plist keys.
	// DefaultTool when empty; letters, digits, hyphens and underscores.
	Tool string
	// Relabel lets Build replace a bundle of the same node and instance
	// built under another label prefix, as an overwrite the caller has
	// confirmed. A bundle of another instance is refused whatever it says.
	// Relabel is ignored for a manager whose bundle is installed where it
	// is unpacked: replacing it would leave its entry under the old label
	// behind.
	Relabel bool
}

// DefaultLabelPrefix is Options.LabelPrefix when it is empty.
const DefaultLabelPrefix = "rhumb"

// DefaultTool is the bundle owner when Options.Tool is empty.
const DefaultTool = "rhumb"

func toolName(tool string) (string, error) {
	if tool == "" {
		return DefaultTool, nil
	}
	if !labelWord.MatchString(tool) {
		return "", fmt.Errorf("tool %q: use letters, digits, '-' and '_'", tool)
	}
	return tool, nil
}

func toolBundleKey(tool string) string {
	return strings.ToUpper(tool[:1]) + tool[1:] + "Bundle"
}

// Preserve the historical default comment byte for byte.
func toolWriter(tool string) string {
	if tool == DefaultTool {
		return "rhumb deploy"
	}
	return tool
}

// labelPrefix is opt's prefix, the default when empty, or an error when
// it holds what a service label cannot.
func labelPrefix(prefix string) (string, error) {
	if prefix == "" {
		return DefaultLabelPrefix, nil
	}
	if !labelWord.MatchString(prefix) {
		return "", fmt.Errorf("label prefix %q: use letters, digits, '-' and '_'", prefix)
	}
	return prefix, nil
}

var labelWord = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// When a release is downloaded.
const (
	DownloadBuild   = "build"
	DownloadInstall = "install"
)

// Build writes the bundle for the exported instance in src into dst.
//
// A bundle is self-contained and does not know where it will be installed:
// ctl finds its own directory when it runs. Rebuilding into an existing
// bundle replaces ctl, bin/, conf/ and manifest.yaml and keeps var/, where
// the running program's state and logs are.
func Build(src, dst string, opt Options) error {
	m, err := bundle.Read(src)
	if err != nil {
		return err
	}
	prefix, err := labelPrefix(opt.LabelPrefix)
	if err != nil {
		return err
	}
	tool, err := toolName(opt.Tool)
	if err != nil {
		return err
	}
	if opt.InstallRoot != "" && !path.IsAbs(opt.InstallRoot) {
		return fmt.Errorf("install root %q is not absolute", opt.InstallRoot)
	}
	if m.Container != nil {
		return buildDocker(m, src, dst, prefix, tool, opt.Relabel)
	}
	if m.Runtime != "host" {
		return fmt.Errorf("%s/%s runs in %s and its manifest has no container: its service holds no docker.yaml", m.Node, m.Instance, m.Runtime)
	}
	platform := platformFor(m, opt)
	mgr, err := managerFor(platform)
	if err != nil {
		return err
	}
	svc, err := LoadService(m.Service, opt.Services)
	if err != nil {
		return err
	}
	if err := mgr.check(svc, platform); err != nil {
		return fmt.Errorf("service %q: %w", m.Service, err)
	}
	download := downloadFor(m, opt)
	source := svc.Source()
	if source == SourceRelease && opt.Binary == "" && download == DownloadInstall {
		source = sourceReleaseOnMachine
	}
	if source == sourceReleaseOnMachine {
		if _, err := svc.Binary.Release.URLFor(platform); err != nil {
			return err
		}
	}
	label := Label(m, prefix)
	if err := checkReplace(dst, m, label, opt.Relabel && mgr.relabel()); err != nil {
		return err
	}

	for _, d := range []string{"bin", "conf"} {
		if err := os.RemoveAll(filepath.Join(dst, d)); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Join(dst, "conf"), 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dst, "bin"), 0o755); err != nil {
		return err
	}
	for _, f := range m.Files {
		mode := os.FileMode(0o600)
		if f.Executable {
			mode = 0o700
		}
		if err := copyFile(filepath.Join(src, f.Path), filepath.Join(dst, "conf", f.Path), mode); err != nil {
			return err
		}
	}
	if err := copyFile(filepath.Join(src, bundle.ManifestFile), filepath.Join(dst, bundle.ManifestFile), 0o600); err != nil {
		return err
	}
	ships, err := shipped(m.Service, opt.Services)
	if err != nil {
		return err
	}
	for name, data := range ships {
		if err := os.WriteFile(filepath.Join(dst, "bin", name), data, 0o755); err != nil {
			return err
		}
	}
	bin := filepath.Join(dst, "bin", svc.Binary.Name)
	switch {
	case opt.Binary != "":
		source = SourceRelease // carried in the bundle like a release
		err = copyFile(opt.Binary, bin, 0o755)
	case source == SourceRelease && download == DownloadBuild:
		err = fetch(svc, platform, bin)
	case source == SourceRelease:
		err = fmt.Errorf("download %q is not %s or %s", download, DownloadBuild, DownloadInstall)
	}
	if err != nil {
		return err
	}
	ctl, err := mgr.ctl(newHostCtl(m, svc, label, source, platform, opt.InstallRoot, tool, mgr))
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dst, "ctl"), ctl, 0o755)
}

// platformFor is the GOOS/GOARCH a host bundle is for: the builder's
// choice, else the node's, else the building machine's.
func platformFor(m bundle.Manifest, opt Options) string {
	return cmp.Or(opt.Platform, m.Platform, runtime.GOOS+"/"+runtime.GOARCH)
}

// downloadFor is when a release is downloaded: the builder's choice, else
// the node's, else on the machine.
func downloadFor(m bundle.Manifest, opt Options) string {
	return cmp.Or(opt.Download, m.Download, DownloadInstall)
}

// checkReplace refuses to build into dst when its ctl is another bundle's.
// With relabel, a bundle of the same node and instance under another label
// prefix is the same bundle.
func checkReplace(dst string, m bundle.Manifest, label string, relabel bool) error {
	old, err := os.ReadFile(filepath.Join(dst, "ctl"))
	if err != nil || bytes.Contains(old, []byte("LABEL="+label+"\n")) {
		return nil
	}
	if relabel {
		if found := oldLabel.FindSubmatch(old); found != nil && strings.HasSuffix(string(found[1]), "."+m.Node+"."+m.Instance) {
			return nil
		}
	}
	return fmt.Errorf("%s holds another bundle; not replacing it", dst)
}

var oldLabel = regexp.MustCompile(`(?m)^LABEL=(\S+)$`)

// Label is the name the service manager knows an instance by, under prefix.
// gc looks for service entries under the same prefix.
func Label(m bundle.Manifest, prefix string) string {
	return prefix + "." + m.Node + "." + m.Instance
}

func copyFile(from, to string, mode os.FileMode) error {
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	return os.WriteFile(to, data, mode)
}

// fetch downloads the service's release for platform, once per machine, and
// unpacks its binary to bin.
func fetch(svc Service, platform, bin string) error {
	rel, err := svc.Binary.Release.Resolve()
	if err != nil {
		return err
	}
	url, err := rel.URLFor(platform)
	if err != nil {
		return err
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	archive := filepath.Join(cache, "rhumb", "downloads", filepath.Base(url))
	if _, err := os.Stat(archive); errors.Is(err, os.ErrNotExist) {
		if err := download(url, archive); err != nil {
			return err
		}
	}
	if !rel.Archive() {
		return copyFile(archive, bin, 0o755)
	}
	tmp, err := os.MkdirTemp("", "rhumb-unpack-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	// tar reads every format a release comes in, xz included, without this
	// program carrying a decompressor for each.
	member := rel.MemberFor(platform, svc.Binary.Name)
	if out, err := exec.Command("tar", "-xf", archive, "-C", tmp, member).CombinedOutput(); err != nil {
		return fmt.Errorf("unpacking %s: %v: %s", filepath.Base(archive), err, out)
	}
	return copyFile(filepath.Join(tmp, filepath.FromSlash(member)), bin, 0o755)
}

func download(url, to string) error {
	resp, err := http.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: %s", url, resp.Status)
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	part := to + ".part"
	f, err := os.Create(part)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(part, to)
}

// shellArg quotes a command argument for sh, turning {bin} and {conf} into
// the installed bundle's directories.
func shellArg(arg string) string {
	q := "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
	q = strings.ReplaceAll(q, "{bin}", `'"$BIN"'`)
	q = strings.ReplaceAll(q, "{conf}", `'"$DIR/conf"'`)
	// A placeholder at either end leaves an empty '' there, which quotes nothing.
	return strings.TrimSuffix(strings.TrimPrefix(q, "''"), "''")
}

// shellArgs quotes each argument with shellArg, space-separated.
func shellArgs(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = shellArg(a)
	}
	return strings.Join(q, " ")
}
