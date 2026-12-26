package bundle

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"

	"github.com/d0u9/rhumb/internal/releaseasset"
	"github.com/d0u9/rhumb/internal/relpath"
)

// CheckAssetOutputs compares declarations against the rendered export before staging.
func (m Manifest) CheckAssetOutputs(assets []releaseasset.ReleaseAsset, reserved ...string) error {
	if len(assets) == 0 {
		return nil
	}
	var outputs []string
	rendered := make(map[string]bool)
	for _, f := range m.Files {
		rendered[f.Path] = true
		outputs = append(outputs, f.Path)
	}
	for _, a := range assets {
		outputs = append(outputs, a.Destination)
		for _, target := range slices.Sorted(maps.Keys(a.Overlay)) {
			if !rendered[a.Overlay[target]] {
				return fmt.Errorf("asset %q overlay source %q is absent from the export", a.ArchiveName(), a.Overlay[target])
			}
		}
	}
	outputs = append(outputs, reserved...)
	tree := make(relpath.Tree)
	for _, output := range outputs {
		if err := tree.AddFile(output); err != nil {
			return err
		}
	}
	return nil
}

func (m Manifest) CheckContainerAssets() error {
	c := m.Container
	if c == nil {
		return nil
	}
	if err := releaseasset.CheckDeclarations(c.Assets); err != nil {
		return err
	}
	if err := m.CheckAssetOutputs(c.Assets, releaseasset.MetadataDir); err != nil {
		return err
	}
	if len(c.Assets) == 0 {
		return nil
	}
	if c.Compose != "" {
		return fmt.Errorf("assets require generated compose")
	}
	for _, a := range c.Assets {
		dest := path.Join(c.Dir, RuntimePath(a.Destination))
		mount, ok := c.AssetMount(a.Destination)
		if err := a.CheckMount(ok, mount.ReadOnly); err != nil {
			return err
		}
		if !mount.Create {
			return fmt.Errorf("asset %q requires a managed mount", a.ArchiveName())
		}
		if mode := mount.FileMode; mode != "" {
			if _, err := strconv.ParseUint(mode, 8, 12); len(mode) != 4 || mode[0] != '0' || err != nil {
				return fmt.Errorf("asset %q has invalid file mode %q", a.ArchiveName(), mode)
			}
		}
		for _, mt := range c.Mounts {
			if mt == mount {
				continue
			}
			if relpath.PathEncloses(mt.Source, dest) || relpath.PathEncloses(dest, mt.Source) || relpath.PathEncloses(path.Clean(mount.Target), path.Clean(mt.Target)) {
				return fmt.Errorf("asset %q overlaps the mount of host path %q", a.ArchiveName(), mt.Source)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(c.Volumes)) {
			if relpath.PathEncloses(path.Clean(mount.Target), path.Clean(c.Volumes[name])) {
				return fmt.Errorf("asset %q is masked by named volume %q", a.ArchiveName(), name)
			}
		}
		for _, f := range m.Files {
			place := f.Place
			if place != "" && !path.IsAbs(place) {
				place = path.Join(c.Dir, place)
			}
			if place != "" && (relpath.PathEncloses(place, dest) || relpath.PathEncloses(dest, place)) {
				return fmt.Errorf("asset %q overlaps placement %q", a.ArchiveName(), f.Path)
			}
		}
	}
	return nil
}

// AssetMount returns the mount that names the asset destination.
func (c Container) AssetMount(destination string) (Mount, bool) {
	source := path.Join(c.Dir, RuntimePath(destination))
	i := slices.IndexFunc(c.Mounts, func(m Mount) bool { return m.Source == source })
	if i < 0 {
		return Mount{}, false
	}
	return c.Mounts[i], true
}
