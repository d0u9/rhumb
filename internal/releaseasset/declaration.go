package releaseasset

import (
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/internal/relpath"
)

const MetadataDir = ".rhumb-release"

// ReleaseAsset is a service's declaration of one managed configuration subtree.
type ReleaseAsset struct {
	GitHub      string            `yaml:"github"`
	Version     string            `yaml:"version"`
	Tag         string            `yaml:"tag"`
	Name        string            `yaml:"name"`
	Destination string            `yaml:"destination"`
	Overlay     map[string]string `yaml:"overlay"`
	Required    []string          `yaml:"required"`
}

var githubRepo = regexp.MustCompile(`^[a-zA-Z0-9_-]+/[a-zA-Z0-9_.-]+$`)

func CheckDeclarations(assets []ReleaseAsset) error {
	var destinations []string
	names := make(map[string]bool)
	for _, a := range assets {
		if err := a.Check(); err != nil {
			return fmt.Errorf("asset %q: %w", a.Name, err)
		}
		if names[a.Name] {
			return fmt.Errorf("duplicate asset name %q", a.Name)
		}
		names[a.Name] = true
		destinations = append(destinations, a.Destination)
	}
	return relpath.CheckFilePaths(slices.Values(destinations), relpath.CheckPath)
}

func (a ReleaseAsset) Check() error {
	if !githubRepo.MatchString(a.GitHub) || strings.HasSuffix(a.GitHub, "/.") || strings.HasSuffix(a.GitHub, "/..") || strings.TrimSpace(a.Version) != a.Version || a.Version == "" {
		return fmt.Errorf("give a GitHub owner/repo and version")
	}
	if a.Tag != "" && strings.Count(a.Tag, "{version}") != 1 {
		return fmt.Errorf("tag must contain one {version}")
	}
	if relpath.CheckPath(a.Name) != nil || path.Base(a.Name) != a.Name || !(strings.HasSuffix(a.Name, ".tar.gz") || strings.HasSuffix(a.Name, ".tgz")) {
		return fmt.Errorf("name must be a GitHub release .tar.gz or .tgz filename")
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

// CheckMount is the common rule for authored and resolved container mounts.
func (a ReleaseAsset) CheckMount(present, readOnly bool) error {
	if !present || !readOnly {
		return fmt.Errorf("asset %q requires a read-only mount at %s", a.Name, a.Destination)
	}
	return nil
}
