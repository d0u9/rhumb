// Package hostprogram is how a program is fetched, started and stopped as a
// process of its machine: the host section of a service's deploy.yaml, and
// what a manifest carries of it. It holds what may be written and what is
// wrong with it; fetching and starting are package deploy's.
package hostprogram

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/internal/releaseasset"
	"github.com/d0u9/rhumb/internal/relpath"
)

// Service is everything a manifest says of a host program: its Program, and
// what deploy.yaml declares for a container too.
type Service struct {
	Program `yaml:",inline"`
	Assets  []releaseasset.ReleaseAsset `yaml:"assets,omitempty"`
	// EnvFiles are rendered files under the runtime root that hold the program's
	// environment as KEY=VALUE lines. ctl reads them as the service user
	// right before the program, so a secret in one never appears in the unit
	// or plist.
	EnvFiles []string `yaml:"env_files,omitempty"`
	// Ships are the files beside the manifest, in ShipsDir, that go into the
	// bundle's bin/ beside the program.
	Ships []string `yaml:"ships,omitempty"`
	// Platform is the one this was chosen for, when the service writes it differently
	// for some. A build for another would install the wrong program.
	Platform string `yaml:"platform,omitempty"`
}

// ShipsDir is the directory of a service, and of an export, that holds the
// files a host program ships.
const ShipsDir = "bin"

// Program is what the host section of deploy.yaml says of a program on one platform.
type Program struct {
	Packages map[string]SystemPackage `yaml:"packages,omitempty"`
	Binary   Binary                   `yaml:"binary"`
	Tools    []Binary                 `yaml:"tools,omitempty"`
	Command  []string                 `yaml:"command"`
	// Requires are programs the machine must have for the bundle to run,
	// which install checks for.
	Requires []string `yaml:"requires,omitempty"`
	Expose   []string `yaml:"expose,omitempty"`
	// SelfSigned is a certificate ctl install makes on the machine, in var/,
	// when it is missing and the rendered configuration names it: for a
	// server whose clients pin or skip verification rather than trust a CA.
	SelfSigned *SelfSigned `yaml:"self_signed,omitempty"`
	// Hooks are commands run as the service user around the program, such as
	// a firewall rule its port range needs: start before it starts, and stop
	// after it ends. A hook whose program is
	// missing or empty is skipped, so a rendered script can opt out by
	// rendering nothing.
	Hooks struct {
		Start []string `yaml:"start,omitempty"`
		Stop  []string `yaml:"stop,omitempty"`
	} `yaml:"hooks,omitempty"`
	// Notice is a command ctl runs after install, start and status to tell
	// the user something only the running program knows, such as the address
	// of its web panel. Its failure is ignored: a notice never fails ctl.
	Notice []string `yaml:"notice,omitempty"`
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
	Release *Release  `yaml:"release,omitempty"`
	Go      *GoSource `yaml:"go,omitempty"`
	// Package names the system package that supplies the executable.
	Package string `yaml:"package,omitempty"`
	// Path is where the program already is on the machine; nothing
	// installs it.
	Path string `yaml:"path,omitempty"`
}

// Release is a published archive holding the binary at its top level.
type Release struct {
	// GitHub is owner/repo; with it, Version may be "latest", resolved
	// when the bundle is built.
	GitHub  string `yaml:"github,omitempty"`
	Version string `yaml:"version"`
	// Tag is the release's tag, {version} filled in; v{version} when
	// empty. A "latest" version is what the tag holds at {version}.
	Tag string `yaml:"tag,omitempty"`
	// Member is the binary's path inside the archive, {version} and
	// {target} filled in; the binary's name, at the top, when empty.
	Member string `yaml:"member,omitempty"`
	// URL is the archive's address, {version} and {target} filled in.
	// With GitHub it may be only the asset's name. An address that names
	// no tar archive is the binary itself.
	URL string `yaml:"url"`
	// Targets maps GOOS/GOARCH to the release's name for the platform.
	Targets map[string]string `yaml:"targets,omitempty"`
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

// SystemPackage maps each supported package manager to an exact package.
type SystemPackage map[string]PackagePin

type PackagePin struct {
	Name    string `yaml:"name"`
	Version string `yaml:"version"`
}

// GoSource is a main package and the version selected for a bundle.
type GoSource struct {
	Package string `yaml:"package"`
	Version string `yaml:"version"`
}

// PackageManagers is every package manager a package may be named for.
func PackageManagers() []string { return []string{"apt", "dnf"} }

var (
	exposedName    = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.+-]*$`)
	packageID      = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	packageName    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9+_.-]*$`)
	packageVersion = regexp.MustCompile(`^[0-9][a-zA-Z0-9+:_.~-]*$`)
)

// Check returns why no machine could run the service, or nil.
func (s Service) Check() error { return cmp.Or(s.Program.Check(), s.checkRest(isKnown)) }

// CheckWritten is Check with the program's expressions not rendered yet.
func (s Service) CheckWritten() error {
	return cmp.Or(s.Program.CheckWritten(), s.checkRest(holdsExpression))
}

// isKnown is the open of what is rendered already: nothing is open.
func isKnown(string) bool { return false }

// holdsExpression is the open of what is not rendered yet.
func holdsExpression(value string) bool { return strings.Contains(value, "{{") }

func (s Service) checkRest(open func(string) bool) error {
	if err := relpath.CheckFilePaths(slices.Values(s.Ships), CheckShip); err != nil {
		return fmt.Errorf("%s/: %w", ShipsDir, err)
	}
	if err := s.checkShipNames(open); err != nil {
		return err
	}
	return checkAssets(s.Assets)
}

// checkShipNames refuses a shipped file under the name of a program a bundle
// puts beside it, which one of the two would replace.
func (s Service) checkShipNames(open func(string) bool) error {
	var taken []string
	if s.Binary.Release != nil || s.Binary.Go != nil {
		taken = append(taken, s.Binary.Name, s.Binary.Name+".gz")
	}
	for _, b := range s.Tools {
		taken = append(taken, b.Name)
	}
	taken = slices.DeleteFunc(taken, open)
	for _, name := range s.Ships {
		if slices.ContainsFunc(taken, func(t string) bool { return strings.EqualFold(t, name) }) {
			return fmt.Errorf("%s/%s has the name of a program the bundle holds; rename the file", ShipsDir, name)
		}
	}
	return nil
}

// CheckShip refuses a shipped file that is not one file of ShipsDir.
func CheckShip(name string) error {
	if strings.Contains(name, "/") {
		return fmt.Errorf("%q is not a file name", name)
	}
	return relpath.CheckPath(name)
}

// checkAssets keeps an archive below the runtime's etc/, which install
// manages.
func checkAssets(assets []releaseasset.ReleaseAsset) error {
	if err := releaseasset.CheckDeclarations(assets); err != nil {
		return err
	}
	for _, a := range assets {
		if !strings.HasPrefix(a.Destination, "etc/") || relpath.PathEncloses("etc/"+releaseasset.MetadataDir, a.Destination) {
			return fmt.Errorf("asset %q: destination must be a managed subtree below etc/, and a container section beside this one mounts that same name", a.Name)
		}
	}
	return nil
}

// ErrOldSchedule is a schedule in the host section, in the words of one platform.
var ErrOldSchedule = errors.New(`host.schedule is no longer read; write schedule at the top level of the file, with its times as every: 15m or at: "03:00"`)

// ErrOldCapabilities is capabilities in the host section, where a container could
// not have them.
var ErrOldCapabilities = errors.New("host.capabilities is no longer read; write capabilities at the top level of the file, each by its plain name, since no expression is read there")

// CheckScheduled returns why the program cannot run on a schedule, or nil.
func (s Program) CheckScheduled() error {
	if len(s.Hooks.Start) > 0 || len(s.Hooks.Stop) > 0 {
		return errors.New("hooks and schedule exclude each other: hooks run once around a program that keeps running, and one with a schedule would run them every time; do what they do in the program's own command")
	}
	return nil
}

// Check returns why the section is wrong, or nil.
func (s Program) Check() error { return s.check(isKnown) }

// CheckWritten is Check of a section whose expressions are not rendered yet:
// what a string holding one becomes is not known, and everything else is.
func (s Program) CheckWritten() error { return s.check(holdsExpression) }

// check leaves out the form of a string that is open: not known yet.
func (s Program) check(open func(string) bool) error {
	if s.Binary.Name == "" || len(s.Command) == 0 {
		return errors.New("binary.name and command are required")
	}
	if c := s.SelfSigned; c != nil {
		pair := slices.DeleteFunc([]string{c.Cert, c.Key}, open)
		if relpath.CheckFilePaths(slices.Values(pair), relpath.CheckPath) != nil {
			return errors.New("self_signed needs cert and key, both relative to var/")
		}
	}
	if err := cmp.Or(s.checkCommands(open), s.checkExpose(open)); err != nil {
		return err
	}
	if err := s.Binary.check(open); err != nil {
		return err
	}
	for _, b := range s.Tools {
		if err := b.check(open); err != nil {
			return fmt.Errorf("tool %q: %w", b.Name, err)
		}
	}
	return s.checkPackages(open)
}

// checkExpose refuses a name that is no command, or one written twice.
func (s Program) checkExpose(open func(string) bool) error {
	names := slices.DeleteFunc(slices.Clone(s.Expose), open)
	for _, name := range names {
		if !exposedName.MatchString(name) {
			return fmt.Errorf("invalid exposed command %q", name)
		}
	}
	return relpath.CheckFilePaths(slices.Values(names), relpath.CheckPath)
}

// checkCommands refuses what ctl could not run as written: an argument of
// several lines, since ctl passes a command on one argument a line, and a hook
// or a notice whose program is a bare name, which ctl would skip as missing.
func (s Program) checkCommands(open func(string) bool) error {
	for _, c := range []struct {
		key      string
		args     []string
		optional bool
	}{
		{"command", s.Command, false}, {"hooks.start", s.Hooks.Start, true},
		{"hooks.stop", s.Hooks.Stop, true}, {"notice", s.Notice, true},
	} {
		for _, arg := range c.args {
			if !open(arg) && strings.ContainsAny(arg, "\r\n\x00") {
				return fmt.Errorf("%s: argument %q is not one line", c.key, arg)
			}
		}
		if !c.optional || len(c.args) == 0 || open(c.args[0]) {
			continue
		}
		if program := c.args[0]; !path.IsAbs(program) && !strings.HasPrefix(program, "{bin}/") && !strings.HasPrefix(program, "{conf}/") {
			return fmt.Errorf("%s: program %q is not a path: begin it with /, {bin}/ or {conf}/", c.key, program)
		}
	}
	return nil
}

// Check returns why the binary cannot be fetched as written, or nil.
func (b Binary) Check() error { return b.check(isKnown) }

func (b Binary) check(open func(string) bool) error {
	if !open(b.Name) && (b.Name == "" || filepath.Base(b.Name) != b.Name || b.Name == "." || b.Name == ".." || strings.ContainsAny(b.Name, "/\\\x00")) {
		return errors.New("binary.name must be a filename")
	}
	if b.Go != nil {
		g := b.Go
		if !open(g.Package) && (g.Package == "" || strings.HasPrefix(g.Package, "-") || strings.ContainsAny(g.Package, "@ \t\r\n")) ||
			!open(g.Version) && (g.Version == "" || strings.ContainsAny(g.Version, "@ \t\r\n")) {
			return errors.New("go source needs a package path and version")
		}
	}
	if names := b.Names(); len(names) != 1 {
		return fmt.Errorf("binary writes %d of release, go, package and path; it takes one", len(names))
	}
	if b.Release != nil && !open(b.Release.URL) {
		return b.Release.check()
	}
	return nil
}

// Source is the one source the definition writes.
func (s Program) Source() string { return s.Binary.Names()[0] }

func (s Program) checkPackages(open func(string) bool) error {
	if ref := s.Binary.Package; ref != "" && !open(ref) && s.Packages[ref] == nil {
		return fmt.Errorf("binary.package %q is not declared in packages", ref)
	}
	seen := map[string]string{}
	for _, id := range slices.Sorted(maps.Keys(s.Packages)) {
		variants := s.Packages[id]
		if !packageID.MatchString(id) || len(variants) == 0 {
			return fmt.Errorf("invalid or empty package %q", id)
		}
		for _, key := range slices.Sorted(maps.Keys(variants)) {
			if !slices.Contains(PackageManagers(), key) {
				return fmt.Errorf("packages.%s: unknown package manager %q", id, key)
			}
			p := variants[key]
			if !open(p.Name) && !packageName.MatchString(p.Name) || !open(p.Version) && !packageVersion.MatchString(p.Version) {
				return fmt.Errorf("packages.%s.%s needs a valid package name and exact version", id, key)
			}
			k := key + "/" + p.Name
			if first, ok := seen[k]; ok {
				return fmt.Errorf("packages.%s and packages.%s both specify %s", id, first, k)
			}
			seen[k] = id
		}
	}
	return nil
}

// VersionAtTag is the version that tag, a release's, holds by TagPattern.
func (r Release) VersionAtTag(tag string) (string, error) {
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

// MemberFor is the binary's path inside the archive for platform.
func (r Release) MemberFor(platform, name string) string {
	if r.Member == "" {
		return name
	}
	return strings.NewReplacer("{version}", r.Version, "{target}", r.Targets[platform]).Replace(r.Member)
}

// URLFor is where the archive for platform ("darwin/arm64") is downloaded
// from. The version must already be resolved.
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
