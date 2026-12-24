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
	"path/filepath"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/internal/hostprogram"
	"github.com/d0u9/rhumb/internal/releaseasset"
	"gopkg.in/yaml.v3"
)

const assetMetadataDir = releaseasset.MetadataDir
const assetChecksums = assetMetadataDir + "/sha256"
const assetReceipt = assetMetadataDir + "/assets.yaml"

type ReleaseAsset = releaseasset.ReleaseAsset

// AssetSourceLocal identifies a caller-provided archive.
const AssetSourceLocal = "local"

// ResolvedAsset identifies the archive used by a built bundle.
type ResolvedAsset struct {
	GitHub      string `yaml:"github,omitempty"`
	Tag         string `yaml:"tag,omitempty"`
	URL         string `yaml:"url,omitempty"`
	Name        string `yaml:"name"`
	ID          int64  `yaml:"id,omitempty"`
	Digest      string `yaml:"digest"`
	Destination string `yaml:"destination"`
	Source      string `yaml:"source,omitempty"`
}

func resolveAsset(a ReleaseAsset, r *releaseResolver) (ResolvedAsset, string, error) {
	if a.URL != "" {
		return ResolvedAsset{URL: releaseasset.ShownAddress(a.URL), Name: a.ArchiveName(), Digest: "sha256:" + strings.ToLower(a.SHA256), Destination: a.Destination}, a.URL, nil
	}
	policy := hostprogram.Release{GitHub: a.GitHub, Tag: a.Tag}
	version := a.Version
	if version != "latest" {
		version = "tag:" + strings.ReplaceAll(policy.TagPattern(), "{version}", version)
	}
	rel, err := r.get(a.GitHub, version)
	if err != nil {
		return ResolvedAsset{}, "", err
	}
	if a.Version == "latest" {
		if _, err := policy.VersionAtTag(rel.Tag); err != nil {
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
		return ResolvedAsset{GitHub: a.GitHub, Tag: rel.Tag, Name: asset.Name, ID: asset.ID, Digest: "sha256:" + strings.ToLower(digest), Destination: a.Destination}, u.String(), nil
	}
	return ResolvedAsset{}, "", fmt.Errorf("release %s has no asset %q", rel.Tag, a.Name)
}

func stageAssets(assets []ReleaseAsset, stage string, r *releaseResolver, overrides map[string]*assetOverride) ([]ResolvedAsset, error) {
	var resolved []ResolvedAsset
	for _, a := range assets {
		item, err := stageAsset(a, stage, r, overrides[a.ArchiveName()])
		if err != nil {
			return nil, fmt.Errorf("asset %s: %w", strings.TrimPrefix(a.GitHub+"/"+a.ArchiveName(), "/"), err)
		}
		resolved = append(resolved, item)
	}
	return resolved, nil
}

func stageAsset(a ReleaseAsset, stage string, r *releaseResolver, local *assetOverride) (ResolvedAsset, error) {
	dest := filepath.Join(stage, filepath.FromSlash(a.Destination))
	if err := os.MkdirAll(dest, 0700); err != nil {
		return ResolvedAsset{}, err
	}
	resolved, err := prepareArchive(a, r, dest, local)
	if err != nil {
		return resolved, err
	}
	for _, target := range slices.Sorted(maps.Keys(a.Overlay)) {
		from := filepath.Join(stage, a.Overlay[target])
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

// assetIndex owns the digests of the carried payload. Both the install
// checksum list and the container's identity read this same value.
type assetIndex map[string]string

func writeAssetReceipt(stage string, assets []ResolvedAsset) error {
	data, err := yaml.Marshal(assets)
	if err != nil {
		return err
	}
	if err := os.Mkdir(filepath.Join(stage, assetMetadataDir), 0700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(stage, assetReceipt), data, 0600)
}

func indexAssetTree(root string) (assetIndex, error) {
	index := make(assetIndex)
	err := fs.WalkDir(os.DirFS(root), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("configuration contains non-regular entry %q", name)
		}
		return index.add(root, name)
	})
	return index, err
}

func (index assetIndex) add(root, name string) error {
	digest, err := fileDigest(filepath.Join(root, filepath.FromSlash(name)))
	if err == nil {
		index[name] = digest
	}
	return err
}

func (index assetIndex) write(root, filename string) (string, int, error) {
	var listing strings.Builder
	for _, name := range slices.Sorted(maps.Keys(index)) {
		fmt.Fprintf(&listing, "%s *./%s\n", index[name], name)
	}
	data := []byte(listing.String())
	if err := os.WriteFile(filepath.Join(root, filename), data, 0600); err != nil {
		return "", 0, err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), len(index) + 1, nil
}

func writeAssetIndex(stage string, assets []ResolvedAsset) (string, int, error) {
	if len(assets) == 0 {
		return "", 0, nil
	}
	if err := writeAssetReceipt(stage, assets); err != nil {
		return "", 0, err
	}
	index, err := indexAssetTree(stage)
	if err != nil {
		return "", 0, err
	}
	return index.write(stage, assetChecksums)
}

// assetOverride holds the local archive choice and pins its first digest
// for all instances in the same batch.
type assetOverride struct{ path, digest string }

// parseAssetOverrides checks caller choices before any bundle is prepared.
func parseAssetOverrides(values []string) (map[string]*assetOverride, error) {
	out := make(map[string]*assetOverride)
	for _, v := range values {
		name, file, ok := strings.Cut(v, "=")
		if !ok || name == "" || file == "" {
			return nil, fmt.Errorf("asset override must be name=path")
		}
		if _, exists := out[name]; exists {
			return nil, fmt.Errorf("duplicate asset override %q", name)
		}
		out[name] = &assetOverride{path: file}
	}
	return out, nil
}

func checkUsedAssetOverrides(overrides map[string]*assetOverride, stages []*stagedBundle) error {
	used := make(map[string]bool)
	for _, stage := range stages {
		for _, asset := range stage.assets {
			used[asset.Name] = true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(overrides)) {
		if !used[name] {
			return fmt.Errorf("asset override %q names no declared asset", name)
		}
	}
	return nil
}

// Reference names the actual source, optionally distinguishing release assets.
func (a ResolvedAsset) Reference(includeAsset bool) string {
	if a.Source == AssetSourceLocal {
		return a.Name + "@" + a.Digest
	}
	if a.URL != "" {
		return a.URL
	}
	ref := a.GitHub + "@" + a.Tag
	if includeAsset {
		return ref + " / " + a.Name
	}
	return ref
}
