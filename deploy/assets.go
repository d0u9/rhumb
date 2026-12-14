package deploy

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/relpath"
	"gopkg.in/yaml.v3"
)

const assetMetadataDir = ".rhumb-release"
const assetChecksums = assetMetadataDir + "/sha256"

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

// ResolvedAsset identifies the archive used by a built bundle.
type ResolvedAsset struct {
	GitHub      string `yaml:"github"`
	Tag         string `yaml:"tag"`
	Name        string `yaml:"name"`
	ID          int64  `yaml:"id"`
	Digest      string `yaml:"digest"`
	Destination string `yaml:"destination"`
}

var githubRepo = regexp.MustCompile(`^[a-zA-Z0-9_-]+/[a-zA-Z0-9_.-]+$`)

func checkAssetDeclarations(assets []ReleaseAsset) error {
	var destinations []string
	for _, a := range assets {
		if err := a.check(); err != nil {
			return fmt.Errorf("asset %q: %w", a.Name, err)
		}
		destinations = append(destinations, a.Destination)
	}
	return relpath.CheckFilePaths(slices.Values(destinations), relpath.CheckPath)
}

func (a ReleaseAsset) check() error {
	if !githubRepo.MatchString(a.GitHub) || strings.HasSuffix(a.GitHub, "/.") || strings.HasSuffix(a.GitHub, "/..") || strings.TrimSpace(a.Version) != a.Version || a.Version == "" {
		return fmt.Errorf("give a GitHub owner/repo and version")
	}
	if a.Tag != "" && strings.Count(a.Tag, "{version}") != 1 {
		return fmt.Errorf("tag must contain one {version}")
	}
	if relpath.CheckPath(a.Name) != nil || path.Base(a.Name) != a.Name || !(strings.HasSuffix(a.Name, ".tar.gz") || strings.HasSuffix(a.Name, ".tgz")) {
		return fmt.Errorf("name must be a GitHub release .tar.gz or .tgz filename")
	}
	if relpath.CheckPath(a.Destination) != nil || !strings.HasPrefix(a.Destination, "conf/") ||
		relpath.PathEncloses("conf/"+assetMetadataDir, a.Destination) {
		return fmt.Errorf("destination must be a managed subtree below conf/")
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

func (a ReleaseAsset) resolve(r *releaseResolver) (ResolvedAsset, string, error) {
	policy := Release{GitHub: a.GitHub, Tag: a.Tag}
	version := a.Version
	if version != "latest" {
		version = "tag:" + strings.ReplaceAll(policy.TagPattern(), "{version}", version)
	}
	rel, err := r.get(a.GitHub, version)
	if err != nil {
		return ResolvedAsset{}, "", err
	}
	if a.Version == "latest" {
		if _, err := policy.versionAtTag(rel.Tag); err != nil {
			return ResolvedAsset{}, "", err
		}
	}
	for _, asset := range rel.Assets {
		if asset.Name != a.Name {
			continue
		}
		digest, ok := strings.CutPrefix(asset.Digest, "sha256:")
		decoded, err := hex.DecodeString(digest)
		u, urlErr := url.Parse(asset.URL)
		if !ok || err != nil || len(decoded) != sha256.Size {
			return ResolvedAsset{}, "", fmt.Errorf("%s has no valid GitHub SHA-256", a.Name)
		}
		if urlErr != nil || u.Scheme != "https" || u.Host != "github.com" || u.User != nil || asset.ID <= 0 {
			return ResolvedAsset{}, "", fmt.Errorf("%s has no usable GitHub asset identity", a.Name)
		}
		return ResolvedAsset{a.GitHub, rel.Tag, asset.Name, asset.ID, "sha256:" + strings.ToLower(digest), a.Destination}, u.String(), nil
	}
	return ResolvedAsset{}, "", fmt.Errorf("release %s has no asset %q", rel.Tag, a.Name)
}

// checkAssetOutputs compares declarations against the rendered export before staging.
func checkAssetOutputs(assets []ReleaseAsset, m bundle.Manifest) error {
	if len(assets) == 0 {
		return nil
	}
	var outputs []string
	rendered := make(map[string]bool)
	for _, f := range m.Files {
		rendered[f.Path] = true
		outputs = append(outputs, "conf/"+f.Path)
	}
	for _, a := range assets {
		outputs = append(outputs, a.Destination)
		for _, target := range slices.Sorted(maps.Keys(a.Overlay)) {
			if !rendered[a.Overlay[target]] {
				return fmt.Errorf("asset %q overlay source %q is absent from the export", a.Name, a.Overlay[target])
			}
		}
	}
	outputs = append(outputs, "conf/"+assetMetadataDir)
	tree := make(relpath.Tree)
	for _, output := range outputs {
		if err := tree.AddFile(output); err != nil {
			return err
		}
	}
	return nil
}

func stageAssets(assets []ReleaseAsset, stage string, r *releaseResolver) ([]ResolvedAsset, error) {
	var resolved []ResolvedAsset
	for _, a := range assets {
		item, err := stageAsset(a, stage, r)
		if err != nil {
			return nil, fmt.Errorf("asset %s/%s: %w", a.GitHub, a.Name, err)
		}
		resolved = append(resolved, item)
	}
	return resolved, nil
}

func stageAsset(a ReleaseAsset, stage string, r *releaseResolver) (ResolvedAsset, error) {
	resolved, address, err := a.resolve(r)
	if err != nil {
		return resolved, err
	}
	dest := filepath.Join(stage, filepath.FromSlash(a.Destination))
	if err := os.MkdirAll(dest, 0700); err != nil {
		return resolved, err
	}
	if err := unpackVerifiedAsset(r.client, address, resolved.Digest, dest, a.Overlay); err != nil {
		return resolved, err
	}
	for _, target := range slices.Sorted(maps.Keys(a.Overlay)) {
		from := filepath.Join(stage, "conf", filepath.FromSlash(a.Overlay[target]))
		if err := copyFile(from, filepath.Join(dest, filepath.FromSlash(target)), 0600); err != nil {
			return resolved, err
		}
	}
	required := make(map[string]bool)
	for _, name := range a.Required {
		required[name] = true
	}
	err = fs.WalkDir(os.DirFS(dest), ".", func(name string, entry fs.DirEntry, err error) error {
		if err == nil && entry.Type().IsRegular() {
			delete(required, name)
		}
		return err
	})
	if err != nil {
		return resolved, err
	}
	if missing := slices.Sorted(maps.Keys(required)); len(missing) > 0 {
		return resolved, fmt.Errorf("required regular file %q is missing", missing[0])
	}
	return resolved, nil
}

func fileDigest(name string) (string, error) {
	f, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func writeAssetIndex(stage string, assets []ResolvedAsset) (string, int, error) {
	if len(assets) == 0 {
		return "", 0, nil
	}
	conf := filepath.Join(stage, "conf")
	data, err := yaml.Marshal(assets)
	if err != nil {
		return "", 0, err
	}
	dir := filepath.Join(conf, assetMetadataDir)
	if err := os.Mkdir(dir, 0700); err != nil {
		return "", 0, err
	}
	if err := os.WriteFile(filepath.Join(dir, "assets.yaml"), data, 0600); err != nil {
		return "", 0, err
	}
	var listing strings.Builder
	count := 0
	err = filepath.WalkDir(conf, func(name string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("configuration contains non-regular entry %q", name)
		}
		rel, err := filepath.Rel(conf, name)
		if err != nil {
			return err
		}
		digest, err := fileDigest(name)
		if err != nil {
			return err
		}
		fmt.Fprintf(&listing, "%s *./%s\n", digest, filepath.ToSlash(rel))
		count++
		return nil
	})
	if err != nil {
		return "", 0, err
	}
	index := listing.String()
	if err := os.WriteFile(filepath.Join(conf, assetChecksums), []byte(index), 0600); err != nil {
		return "", 0, err
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(index))), count + 1, nil
}
