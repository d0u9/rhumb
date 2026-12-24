package deploy

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/envfile"
	"github.com/d0u9/rhumb/internal/hostprogram"
	"github.com/d0u9/rhumb/internal/releaseasset"
)

// Options are the choices Build leaves to its caller.
type Options struct {
	// GoToolchain is the explicitly selected Go SDK executable.
	GoToolchain string
	// Platform is the target's GOOS/GOARCH, the node's when empty. A host
	// bundle needs one of the two.
	Platform string
	// Binary is a local program to bundle instead of what the source
	// would give, for a machine with no network or a build of one's own.
	Binary string
	// Assets are per-build name=path overrides.
	Assets []string
	// Download says when a release is downloaded: DownloadInstall by ctl
	// install on the machine, which keeps the bundle small and needs the
	// machine online, or DownloadBuild into the bundle. Empty is what the
	// manifest's node says, and DownloadInstall when it says nothing.
	Download string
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

// CheckDownload refuses a download that is neither DownloadBuild nor
// DownloadInstall. Empty is allowed: it means the manifest's choice.
func CheckDownload(download string) error {
	if download == "" || download == DownloadBuild || download == DownloadInstall {
		return nil
	}
	return fmt.Errorf("unknown download %q; give %s or %s", download, DownloadBuild, DownloadInstall)
}

// Build writes the bundle for the exported instance in src into dst.
//
// A bundle is self-contained and does not know where it will be installed:
// ctl finds its own directory when it runs. Rebuilding into an existing
// bundle replaces ctl, bin/, conf/ and manifest.yaml and keeps var/, where
// the running program's state and logs are.
func Build(src, dst string, opt Options) error {
	_, err := BuildAll([]BuildTarget{{Source: src, Destination: dst}}, opt)
	return err
}

// checkReplace refuses to build into dst when its ctl is another bundle's.
// With relabel, a bundle of the same node and instance under another label
// prefix is the same bundle.
func checkReplace(dst string, m bundle.Manifest, label string, relabel bool) error {
	old, err := os.ReadFile(filepath.Join(dst, IdentityFile))
	if errors.Is(err, os.ErrNotExist) || bytes.Contains(old, []byte("LABEL="+label+"\n")) {
		return nil
	}
	if err != nil {
		return err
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

// copyEnvFile copies one of env_files in the form every program that reads it to
// start another takes alike.
func copyEnvFile(from, to string) error {
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	vars, err := envfile.Parse(data)
	if err != nil {
		return fmt.Errorf("env_files: %s: %w", filepath.Base(from), err)
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	return os.WriteFile(to, envfile.Encode(vars), 0o600)
}

// fetch downloads the selected version into private build storage and
// unpacks its binary to bin.
func fetch(svc hostprogram.Service, platform, bin string, releases *releaseResolver) error {
	rel, err := resolveRelease(*svc.Binary.Release, releases)
	if err != nil {
		return err
	}
	url, err := rel.URLFor(platform)
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "rhumb-release-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	archive := filepath.Join(tmp, "archive")
	if err := download(releases.client, url, archive); err != nil {
		return err
	}
	if !rel.Archive() {
		return copyFile(archive, bin, 0o755)
	}
	// tar reads every format a release comes in, xz included, without this
	// program carrying a decompressor for each.
	member := rel.MemberFor(platform, svc.Binary.Name)
	if out, err := exec.Command("tar", "-xf", archive, "-C", tmp, member).CombinedOutput(); err != nil {
		return fmt.Errorf("unpacking %s: %v: %s", filepath.Base(archive), err, out)
	}
	return copyFile(filepath.Join(tmp, filepath.FromSlash(member)), bin, 0o755)
}

func download(client *http.Client, url, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	part := to + ".part"
	f, err := os.Create(part)
	if err != nil {
		return err
	}
	if err := receiveDownload(client, url, f, 0); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(part, to)
}

func receiveDownload(client *http.Client, address string, writer io.Writer, limit int64) error {
	resp, err := client.Get(address)
	if err != nil {
		// The client's own error repeats the address whole.
		var failed *url.Error
		if errors.As(err, &failed) {
			err = failed.Err
		}
		return fmt.Errorf("download %s: %w", releaseasset.ShownAddress(address), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: %s", releaseasset.ShownAddress(address), resp.Status)
	}
	var input io.Reader = resp.Body
	if limit != 0 {
		input = io.LimitReader(input, limit+1)
	}
	n, err := io.Copy(writer, input)
	if err == nil && limit != 0 && n > limit {
		return fmt.Errorf("download exceeds %d bytes", limit)
	}
	return err
}

// shellArg quotes a command argument for sh, turning {bin} and {conf} into
// the installed bundle's directories.
func shellArg(arg string) string {
	q := "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
	q = strings.ReplaceAll(q, "{bin}", `'"$BIN"'`)
	q = strings.ReplaceAll(q, "{conf}", `'"$ROOT"'`)
	// A placeholder at either end leaves an empty '' there, which quotes nothing.
	if q != "''" {
		q = strings.TrimSuffix(strings.TrimPrefix(q, "''"), "''")
	}
	return q
}

// shellArgs quotes each argument with shellArg, space-separated.
func shellArgs(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = shellArg(a)
	}
	return strings.Join(q, " ")
}
