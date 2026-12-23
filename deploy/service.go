package deploy

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/internal/releaseasset"
	"github.com/d0u9/rhumb/internal/relpath"
	"gopkg.in/yaml.v3"
)

// Service is how a service's program is fetched and started on a machine:
// what the manifest does not say, because it is the same for every instance
// of the service.
type Service struct {
	Packages map[string]SystemPackage `yaml:"packages"`
	Assets   []ReleaseAsset           `yaml:"assets"`
	Binary   Binary                   `yaml:"binary"`
	Tools    []Binary                 `yaml:"tools"`
	Command  []string                 `yaml:"command"`
	// Requires are programs the machine must have for the bundle to run,
	// which install checks for.
	Requires []string `yaml:"requires"`
	// EnvFiles are rendered files under the runtime root that hold the program's
	// environment as KEY=VALUE lines. Only the service manager reads them,
	// so a secret in one never appears in the unit or plist.
	EnvFiles []string `yaml:"env_files"`
	Expose   []string `yaml:"expose"`
	// Capabilities are the Linux capabilities the program is given beyond
	// an ordinary user's, such as CAP_NET_BIND_SERVICE to listen below
	// 1024. It gets no other: a unit without any keeps none.
	Capabilities []string `yaml:"capabilities"`
	// SelfSigned is a certificate ctl install makes on the machine, in var/,
	// when it is missing and the rendered configuration names it: for a
	// server whose clients pin or skip verification rather than trust a CA.
	SelfSigned *SelfSigned `yaml:"self_signed"`
	// Hooks are commands systemd runs as the service user around the program, such as
	// a firewall rule its port range needs: start before it starts, stop
	// after it stops, and stop again on uninstall. A hook whose program is
	// missing or empty is skipped, so a rendered script can opt out by
	// rendering nothing.
	Hooks struct {
		Start []string `yaml:"start"`
		Stop  []string `yaml:"stop"`
	} `yaml:"hooks"`
	// Notice is a command ctl runs after install, start and status to tell
	// the user something only the running program knows, such as the address
	// of its web panel. Its failure is ignored: a notice never fails ctl.
	Notice []string `yaml:"notice"`
	// Schedule is a systemd OnCalendar expression run by a timer; empty
	// keeps the program resident.
	Schedule string `yaml:"schedule"`
}

// SelfSigned names the pair's files, relative to var/. The certificate is
// for the instance's published names, valid ten years, and never replaced.
type SelfSigned struct {
	Cert string `yaml:"cert"`
	Key  string `yaml:"key"`
}

// Binary names an executable and its single source.
type Binary struct {
	Name    string `yaml:"name"`
	Sources `yaml:",inline"`
}

// Sources are the ways a service's binary may reach a machine. A
// definition writes one.
type Sources struct {
	// Release downloads a published archive when the bundle is built, so
	// the bundle carries the program and the machine needs no network.
	Release *Release  `yaml:"release"`
	Go      *GoSource `yaml:"go"`
	// Package names the system package that supplies the executable.
	Package string `yaml:"package"`
	// Path is where the program already is on the machine; nothing
	// installs it.
	Path string `yaml:"path"`
}

// Release is a published archive holding the binary at its top level.
type Release struct {
	// GitHub is owner/repo; with it, Version may be "latest", resolved
	// when the bundle is built.
	GitHub  string `yaml:"github"`
	Version string `yaml:"version"`
	// Tag is the release's tag, {version} filled in; v{version} when
	// empty. A "latest" version is what the tag holds at {version}.
	Tag string `yaml:"tag"`
	// Member is the binary's path inside the archive, {version} and
	// {target} filled in; the binary's name, at the top, when empty.
	Member string `yaml:"member"`
	// URL is the archive's address, {version} and {target} filled in.
	// With GitHub it may be only the asset's name. An address that names
	// no tar archive is the binary itself.
	URL string `yaml:"url"`
	// Targets maps GOOS/GOARCH to the release's name for the platform.
	Targets map[string]string `yaml:"targets"`
}

// Source names.
const (
	SourceRelease = "release"
	SourceGo      = "go"
	SourcePackage = "package"
	SourcePath    = "path"
)

// Names is the sources written, in a fixed order.
func (s Sources) Names() []string {
	var out []string
	if s.Release != nil {
		out = append(out, SourceRelease)
	}
	if s.Go != nil {
		out = append(out, SourceGo)
	}
	if s.Package != "" {
		out = append(out, SourcePackage)
	}
	if s.Path != "" {
		out = append(out, SourcePath)
	}
	return out
}

// shipped is the files a definition puts in bin/ beside the program, by
// name: what <dir>/<name>/ holds. Subdirectories are skipped.
func shipped(name, dir string) (map[string][]byte, error) {
	if dir == "" {
		return nil, nil
	}
	root := filepath.Join(dir, name)
	if info, err := os.Lstat(root); err == nil && !info.IsDir() {
		return nil, errors.New("shipped directory must not be a link")
	}
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("non-regular shipped file %q", e.Name())
		}
		data, err := os.ReadFile(filepath.Join(root, e.Name()))
		if err != nil {
			return nil, err
		}
		out[e.Name()] = data
	}
	return out, nil
}

// LoadService reads name's definition, <dir>/<name>.yaml. rhumb holds no
// definition of its own: what a user deploys is the user's to define.
func LoadService(name, dir string) (Service, error) {
	var s Service
	if dir == "" {
		return s, fmt.Errorf("service %q has no deploy definition: no definitions directory was given", name)
	}
	data, err := os.ReadFile(filepath.Join(dir, name+".yaml"))
	if errors.Is(err, fs.ErrNotExist) {
		return s, fmt.Errorf("service %q has no deploy definition in %s", name, dir)
	}
	if err != nil {
		return s, err
	}
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	dec.KnownFields(true)
	if err := dec.Decode(&s); err != nil {
		return s, fmt.Errorf("service %q: %w", name, err)
	}
	if s.Binary.Name == "" || len(s.Command) == 0 {
		return s, fmt.Errorf("service %q: binary.name and command are required", name)
	}
	for _, c := range s.Capabilities {
		if !strings.HasPrefix(c, "CAP_") || strings.ContainsAny(c, " \t\n") {
			return s, fmt.Errorf("service %q: capability %q is not a CAP_ name", name, c)
		}
	}
	if c := s.SelfSigned; c != nil && (relpath.CheckFilePaths(slices.Values([]string{c.Cert, c.Key}), relpath.CheckPath) != nil) {
		return s, fmt.Errorf("service %q: self_signed needs cert and key, both relative to var/", name)
	}
	if err := s.checkCommands(); err != nil {
		return s, fmt.Errorf("service %q: %w", name, err)
	}
	if err := s.Binary.check(); err != nil {
		return s, fmt.Errorf("service %q: %w", name, err)
	}
	if err := s.checkPackages(); err != nil {
		return s, fmt.Errorf("service %q: %w", name, err)
	}
	return s, checkHostAssetDeclarations(s.Assets)
}

// checkCommands refuses what ctl could not run as written: an argument of
// several lines, since ctl passes a command on one argument a line, and a hook
// or a notice whose program is a bare name, which ctl would skip as missing.
func (s Service) checkCommands() error {
	for _, c := range []struct {
		key      string
		args     []string
		optional bool
	}{
		{"command", s.Command, false}, {"hooks.start", s.Hooks.Start, true},
		{"hooks.stop", s.Hooks.Stop, true}, {"notice", s.Notice, true},
	} {
		for _, arg := range c.args {
			if strings.ContainsAny(arg, "\r\n\x00") {
				return fmt.Errorf("%s: argument %q is not one line", c.key, arg)
			}
		}
		if !c.optional || len(c.args) == 0 {
			continue
		}
		if program := c.args[0]; !path.IsAbs(program) && !strings.HasPrefix(program, "{bin}/") && !strings.HasPrefix(program, "{conf}/") {
			return fmt.Errorf("%s: program %q is not a path: begin it with /, {bin}/ or {conf}/", c.key, program)
		}
	}
	return nil
}

func (b Binary) check() error {
	if b.Name == "" || filepath.Base(b.Name) != b.Name || b.Name == "." || b.Name == ".." || strings.ContainsAny(b.Name, "/\\\x00") {
		return errors.New("binary.name must be a filename")
	}
	if b.Go != nil {
		g := b.Go
		if g.Package == "" || strings.HasPrefix(g.Package, "-") || strings.ContainsAny(g.Package, "@ \t\r\n") ||
			g.Version == "" || strings.ContainsAny(g.Version, "@ \t\r\n") {
			return errors.New("go source needs a package path and version")
		}
	}
	if names := b.Names(); len(names) != 1 {
		return fmt.Errorf("binary writes %d of release, go, package and path; it takes one", len(names))
	}
	if b.Release != nil {
		return b.Release.check()
	}
	return nil
}

// Source is the one source the definition writes.
func (s Service) Source() string { return s.Binary.Names()[0] }

// resolve fills a "latest" version in from GitHub.
func (r Release) resolve(releases *releaseResolver) (Release, error) {
	if r.Version != "latest" {
		return r, nil
	}
	if r.GitHub == "" {
		return r, errors.New("release: version latest needs github")
	}
	rel, err := releases.get(r.GitHub, "latest")
	if err != nil {
		return r, err
	}
	version, err := r.versionAtTag(rel.Tag)
	if err != nil {
		return r, err
	}
	r.Version = version
	return r, nil
}

func (r Release) versionAtTag(tag string) (string, error) {
	prefix, suffix, _ := strings.Cut(r.TagPattern(), "{version}")
	version, hasPrefix := strings.CutPrefix(tag, prefix)
	version, hasSuffix := strings.CutSuffix(version, suffix)
	if !hasPrefix || !hasSuffix || version == "" {
		return "", fmt.Errorf("latest release of %s is tagged %s, not %s", r.GitHub, tag, r.TagPattern())
	}
	return version, nil
}

// TagPattern is the release's tag with {version} in it.
func (r Release) TagPattern() string {
	if r.Tag == "" {
		return "v{version}"
	}
	return r.Tag
}

// These two tables stay in code by the maintainer's decision: they name file
// formats, which no user would set differently.

// tarSuffixes end the name of a tar archive that spells no ".tar".
var tarSuffixes = []string{".tgz", ".taz", ".tbz", ".tbz2", ".txz", ".tlz", ".tzst"}

// packedSuffixes end the name of a file that holds a program and is none,
// in a form no source unpacks.
var packedSuffixes = []string{".zip", ".7z", ".rar", ".gz", ".bz2", ".xz", ".lzma", ".zst", ".deb", ".rpm", ".apk", ".pkg", ".dmg", ".msi"}

func hasSuffix(name string, suffixes []string) bool {
	return slices.ContainsFunc(suffixes, func(s string) bool { return strings.HasSuffix(strings.ToLower(name), s) })
}

// Archive says whether the release is a tar archive holding the binary,
// rather than the binary itself.
func (r Release) Archive() bool {
	name := path.Base(r.URL)
	return strings.Contains(name, ".tar") || hasSuffix(name, tarSuffixes)
}

// check refuses a release that would be installed as the program unopened.
func (r Release) check() error {
	if name := path.Base(r.URL); !r.Archive() && hasSuffix(name, packedSuffixes) {
		return fmt.Errorf("release %s: only a tar archive is unpacked; name one, or the program itself", name)
	}
	return nil
}

// URLFor is where the archive for platform ("darwin/arm64") is downloaded
// from. The version must already be resolved.
// MemberFor is the binary's path inside the archive for platform.
func (r Release) MemberFor(platform, name string) string {
	if r.Member == "" {
		return name
	}
	return strings.NewReplacer("{version}", r.Version, "{target}", r.Targets[platform]).Replace(r.Member)
}

func (r Release) URLFor(platform string) (string, error) {
	target, ok := r.Targets[platform]
	if !ok {
		known := slices.Sorted(maps.Keys(r.Targets))
		return "", fmt.Errorf("the release has no build for %s, only %s", platform, strings.Join(known, ", "))
	}
	url := r.URL
	if r.GitHub != "" && !strings.Contains(url, "://") {
		url = "https://github.com/" + r.GitHub + "/releases/download/" + r.TagPattern() + "/" + url
	}
	return strings.NewReplacer("{version}", r.Version, "{target}", target).Replace(url), nil
}

// Host assets are managed configuration below the host runtime's etc/ tree.
func checkHostAssetDeclarations(assets []ReleaseAsset) error {
	if err := releaseasset.CheckDeclarations(assets); err != nil {
		return err
	}
	for _, a := range assets {
		if !strings.HasPrefix(a.Destination, "etc/") || relpath.PathEncloses("etc/"+assetMetadataDir, a.Destination) {
			return fmt.Errorf("asset %q: destination must be a managed subtree below etc/", a.Name)
		}
	}
	return nil
}
