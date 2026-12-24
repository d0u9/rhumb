package releaseasset

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/internal/relpath"
)

const MetadataDir = ".rhumb-release"

// ReleaseAsset is a service's declaration of one managed configuration subtree.
type ReleaseAsset struct {
	// GitHub, Version, Tag and Name are an archive of a GitHub release, which says its
	// digest itself. Beside a URL, Name replaces the file name at its end.
	GitHub  string `yaml:"github,omitempty"`
	Version string `yaml:"version,omitempty"`
	Tag     string `yaml:"tag,omitempty"`
	Name    string `yaml:"name,omitempty"`
	// URL and SHA256 are one archive anywhere else.
	URL         string            `yaml:"url,omitempty"`
	SHA256      string            `yaml:"sha256,omitempty"`
	Destination string            `yaml:"destination"`
	Overlay     map[string]string `yaml:"overlay"`
	Required    []string          `yaml:"required"`
}

var digest = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

var githubRepo = regexp.MustCompile(`^[a-zA-Z0-9_-]+/[a-zA-Z0-9_.-]+$`)

func CheckDeclarations(assets []ReleaseAsset) error {
	var destinations []string
	names := make(map[string]bool)
	for _, a := range assets {
		if err := a.Check(); err != nil {
			return fmt.Errorf("asset %q: %w", a.ArchiveName(), err)
		}
		if names[a.ArchiveName()] {
			return fmt.Errorf("duplicate asset name %q", a.ArchiveName())
		}
		names[a.ArchiveName()] = true
		destinations = append(destinations, a.Destination)
	}
	return relpath.CheckFilePaths(slices.Values(destinations), relpath.CheckPath)
}

func (a ReleaseAsset) Check() error {
	if err := a.checkSource(); err != nil {
		return err
	}
	if name := a.ArchiveName(); relpath.CheckPath(name) != nil || path.Base(name) != name || !(strings.HasSuffix(name, ".tar.gz") || strings.HasSuffix(name, ".tgz")) {
		return errors.New("name must be a .tar.gz or .tgz filename; with url, it is the end of that unless written")
	}
	if err := relpath.CheckPath(a.Destination); err != nil {
		return fmt.Errorf("destination: %w", err)
	}
	for _, target := range slices.Sorted(maps.Keys(a.Overlay)) {
		if err := relpath.CheckPath(target); err != nil {
			return err
		}
		if err := relpath.CheckPath(a.Overlay[target]); err != nil {
			return err
		}
	}
	if err := relpath.CheckFilePaths(maps.Keys(a.Overlay), relpath.CheckPath); err != nil {
		return err
	}
	return relpath.CheckFilePaths(slices.Values(a.Required), relpath.CheckPath)
}

// checkSource refuses an archive that is not said in one way, whole.
func (a ReleaseAsset) checkSource() error {
	if a.URL == "" && a.SHA256 == "" {
		if !githubRepo.MatchString(a.GitHub) || strings.HasSuffix(a.GitHub, "/.") || strings.HasSuffix(a.GitHub, "/..") || strings.TrimSpace(a.Version) != a.Version || a.Version == "" {
			return errors.New("give a GitHub owner/repo and version, or url and sha256")
		}
		if a.Tag != "" && strings.Count(a.Tag, "{version}") != 1 {
			return errors.New("tag must contain one {version}")
		}
		return nil
	}
	if a.GitHub != "" || a.Version != "" || a.Tag != "" {
		return errors.New("github, version and tag are of a GitHub release; with url write sha256, and a name when the address does not end in one")
	}
	u, err := url.Parse(a.URL)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
		return fmt.Errorf("url %q is not an http or https address", a.URL)
	}
	if u.User != nil {
		return errors.New("url holds a user or a password, which the manifest would carry; only a public archive can be named")
	}
	if !digest.MatchString(a.SHA256) {
		return errors.New("sha256 must be the archive's digest, as 64 hexadecimal digits")
	}
	return nil
}

// ArchiveName is the file name of a's archive, by which a build replaces it.
func (a ReleaseAsset) ArchiveName() string {
	if u, err := url.Parse(a.URL); a.Name == "" && a.URL != "" && err == nil {
		return path.Base(u.Path)
	}
	return a.Name
}

// ShownAddress is address as it is printed and recorded: without what may be a secret,
// its user and its query.
func ShownAddress(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return "an address that cannot be read"
	}
	u.User, u.RawQuery, u.Fragment = nil, "", ""
	return u.String()
}

// CheckMount is the common rule for authored and resolved container mounts.
func (a ReleaseAsset) CheckMount(present, readOnly bool) error {
	if !present || !readOnly {
		return fmt.Errorf("asset %q requires a read-only mount at %s", a.ArchiveName(), a.Destination)
	}
	return nil
}
