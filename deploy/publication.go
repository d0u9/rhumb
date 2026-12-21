package deploy

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/d0u9/rhumb/internal/relpath"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/bundle"
)

// BuildTarget maps one existing export to a bundle destination.
type BuildTarget struct{ Source, Destination string }

// IdentityFile identifies the existing bundle before replacement.
const IdentityFile = "ctl"

// HostManagedFile records the files a host bundle owns across rebuilds.
const HostManagedFile = ".rhumb-managed"

// BuildResult reports the release assets actually written to a destination.
type BuildResult struct {
	Destination string
	Assets      []ResolvedAsset
	// Managed includes obsolete entries that must disappear on replacement.
	Managed  []string
	Warnings []string
	Plan     []string
}

type stagedBundle struct {
	destination, work, payload string
	lock                       *os.File
	managed                    []string
	assets                     []ResolvedAsset
	keepBackup                 bool
	warnings                   []string
	plan                       []string
}

// BuildAll prepares every target before publishing any. A publication failure
// restores the managed paths of that target and returns earlier successes.
func BuildAll(targets []BuildTarget, opt Options) ([]BuildResult, error) {
	return buildAll(targets, opt, newReleaseResolver())
}

func buildAll(targets []BuildTarget, opt Options, releases *releaseResolver) ([]BuildResult, error) {
	overrides, err := parseAssetOverrides(opt.Assets)
	if err != nil {
		return nil, err
	}
	sources := buildSources{releases: releases, assets: overrides}
	if err := CheckDownload(opt.Download); err != nil {
		return nil, err
	}
	prefix, err := labelPrefix(opt.LabelPrefix)
	if err != nil {
		return nil, err
	}
	tool, err := toolName(opt.Tool)
	if err != nil {
		return nil, err
	}
	if opt.InstallRoot != "" && !path.IsAbs(opt.InstallRoot) {
		return nil, fmt.Errorf("install root %q is not absolute", opt.InstallRoot)
	}
	var stages []*stagedBundle
	defer func() {
		for _, s := range stages {
			s.close()
		}
	}()
	for _, target := range targets {
		s, err := newStage(target.Destination)
		if err != nil {
			return nil, targetError(target.Destination, len(targets), err)
		}
		stages = append(stages, s)
		if err := s.prepare(target.Source, opt, prefix, tool, sources); err != nil {
			return nil, targetError(s.destination, len(targets), err)
		}
	}
	if err := checkUsedAssetOverrides(overrides, stages); err != nil {
		return nil, err
	}
	var results []BuildResult
	for i, s := range stages {
		if err := s.publish(); err != nil {
			return results, targetError(s.destination, len(targets), err)
		}
		results = append(results, BuildResult{targets[i].Destination, s.assets, s.managed, s.warnings, s.plan})
	}
	return results, nil
}

func targetError(dst string, count int, err error) error {
	if count == 1 {
		return err
	}
	return fmt.Errorf("%s: %w", dst, err)
}

func newStage(dst string) (*stagedBundle, error) {
	if dst == "" {
		return nil, errors.New("bundle destination is empty")
	}
	dst, err := filepath.Abs(dst)
	if err != nil {
		return nil, err
	}
	parent := filepath.Dir(dst)
	if dst == parent {
		return nil, errors.New("bundle destination cannot be a filesystem root")
	}
	base := dst
	info, err := os.Lstat(dst)
	if errors.Is(err, fs.ErrNotExist) {
		base = parent
		if err := os.MkdirAll(parent, 0700); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	} else if !info.IsDir() {
		return nil, errors.New("bundle destination must be a directory")
	}
	lock, err := lockBundleDirectory(base, dst)
	if err != nil {
		return nil, err
	}
	work := filepath.Join(base, ".rhumb-build-"+filepath.Base(dst))
	s := &stagedBundle{destination: dst, work: work, payload: filepath.Join(work, "bundle"), lock: lock}
	if err := s.reset(); err != nil {
		lock.Close()
		return nil, err
	}
	if err := os.Mkdir(work, 0700); err != nil {
		lock.Close()
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(work, "owner"), []byte(dst), 0600); err != nil {
		s.close()
		return nil, err
	}
	if err := os.MkdirAll(s.payload, 0700); err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

func (s *stagedBundle) reset() error {
	info, err := os.Lstat(s.work)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("unexpected bundle work path %s", s.work)
	}
	marker, err := os.ReadFile(filepath.Join(s.work, "owner"))
	if errors.Is(err, fs.ErrNotExist) {
		return os.Remove(s.work)
	}
	if err != nil || string(marker) != s.destination {
		return fmt.Errorf("unrecognised bundle work directory %s", s.work)
	}
	if err := s.recover(); err != nil {
		return err
	}
	return os.RemoveAll(s.work)
}

func (s *stagedBundle) close() {
	if !s.keepBackup {
		os.RemoveAll(s.work)
	}
	s.lock.Close()
}

func (s *stagedBundle) prepare(src string, opt Options, prefix, tool string, sources buildSources) error {
	info, err := os.Lstat(s.destination)
	switch {
	case err == nil && !info.IsDir():
		return errors.New("bundle destination must be a directory")
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return err
	}
	m, err := bundle.Read(src)
	if err != nil {
		return err
	}
	if !commandName.MatchString(Label(m, prefix)) {
		return errors.New("unsafe service label")
	}
	if err := m.CheckFiles(); err != nil {
		return err
	}
	rt, err := runtimeFor(m)
	if err != nil {
		return fmt.Errorf("%s/%s runs in %s and its manifest has no container: %w", m.Node, m.Instance, m.Runtime, err)
	}
	s.warnings = append(StorageWarnings(m), runtimeLinkWarnings(s.destination)...)
	if err := rt.build(m, src, s, opt, prefix, tool, sources); err != nil {
		return err
	}
	if slices.Contains(s.managed, HostManagedFile) {
		return s.previousFiles()
	}
	return s.refuseUnmanaged()
}

// refuseUnmanaged keeps a directory that is not a bundle from losing files
// that share a bundle's names.
func (s *stagedBundle) refuseUnmanaged() error {
	if found, err := bundleEntryExists(filepath.Join(s.destination, IdentityFile)); err != nil || found {
		return err
	}
	for _, name := range s.managed {
		if found, err := bundleEntryExists(filepath.Join(s.destination, name)); err != nil {
			return err
		} else if found {
			return fmt.Errorf("refusing to replace unmanaged bundle entry %q", name)
		}
	}
	return nil
}

type publicationEntry struct {
	Name     string
	Incoming bool
}

func (s *stagedBundle) publish() error {
	if _, err := os.Lstat(s.destination); errors.Is(err, fs.ErrNotExist) {
		return os.Rename(s.payload, s.destination)
	} else if err != nil {
		return err
	}
	backup := filepath.Join(s.work, "previous")
	if err := os.Mkdir(backup, 0700); err != nil {
		return err
	}
	var plan []publicationEntry
	for _, name := range s.managed {
		incoming, err := bundleEntryExists(filepath.Join(s.payload, name))
		if err != nil {
			return err
		}
		plan = append(plan, publicationEntry{name, incoming})
	}
	journal := filepath.Join(s.work, "publish.json")
	data, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	draft := journal + ".tmp"
	if err := os.WriteFile(draft, data, 0600); err != nil {
		return err
	}
	if err := os.Rename(draft, journal); err != nil {
		return err
	}
	if err := s.apply(plan); err != nil {
		recovery := s.recover()
		s.keepBackup = recovery != nil
		return errors.Join(err, recovery)
	}
	if err := os.Remove(journal); err != nil {
		s.keepBackup = true
		return err
	}
	return nil
}

func (s *stagedBundle) apply(plan []publicationEntry) error {
	for _, entry := range plan {
		live := filepath.Join(s.destination, entry.Name)
		old := filepath.Join(s.work, "previous", entry.Name)
		if err := os.MkdirAll(filepath.Dir(old), 0700); err != nil {
			return err
		}
		if err := os.Rename(live, old); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if entry.Incoming {
			if err := os.MkdirAll(filepath.Dir(live), 0700); err != nil {
				return err
			}
			if err := os.Rename(filepath.Join(s.payload, entry.Name), live); err != nil {
				return err
			}
		}
	}
	return nil
}

func bundleEntryExists(name string) (bool, error) {
	_, err := os.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (s *stagedBundle) recover() error {
	journal := filepath.Join(s.work, "publish.json")
	data, err := os.ReadFile(journal)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var plan []publicationEntry
	if err := json.Unmarshal(data, &plan); err != nil {
		return err
	}
	for _, entry := range slices.Backward(plan) {
		if !fs.ValidPath(entry.Name) || entry.Name == "." || !filepath.IsLocal(entry.Name) {
			return errors.New("invalid bundle publication path")
		}
		for _, base := range []string{s.destination, s.payload, filepath.Join(s.work, "previous")} {
			if err := checkParents(base, entry.Name); err != nil {
				return err
			}
		}
		payload := filepath.Join(s.payload, entry.Name)
		live := filepath.Join(s.destination, entry.Name)
		old := filepath.Join(s.work, "previous", entry.Name)
		staged, err := bundleEntryExists(payload)
		if err != nil {
			return err
		}
		if entry.Incoming && !staged {
			if err := os.Rename(live, payload); err != nil {
				return err
			}
		}
		if err := os.Rename(old, live); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return os.Remove(journal)
}

// checkParents never follows an existing directory link during publication.
func checkParents(base, name string) error {
	for _, dir := range slices.Backward(slices.Collect(relpath.Parents(name))) {
		info, err := os.Lstat(filepath.Join(base, dir))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("unsafe bundle directory %q", dir)
		}
	}
	return nil
}

func (s *stagedBundle) previousFiles() error {
	file := filepath.Join(s.destination, HostManagedFile)
	info, err := os.Lstat(file)
	if err == nil && !info.Mode().IsRegular() {
		return errors.New("invalid bundle ownership file")
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	previous := make(map[string]bool)
	incoming := make(map[string]bool, len(s.managed))
	for _, name := range s.managed {
		incoming[name] = true
	}
	if err == nil {
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		for name := range strings.SplitSeq(strings.TrimSuffix(string(data), "\n"), "\n") {
			if relpath.CheckPath(name) != nil || !filepath.IsLocal(name) || name == HostManagedFile || previous[name] || relpath.PathEncloses(bundle.RuntimePath("var"), name) {
				return errors.New("invalid managed bundle path")
			}
			previous[name] = true
			if !incoming[name] {
				s.managed = append(s.managed, name)
			}
		}
	}
	for _, name := range s.managed {
		if err := checkParents(s.destination, name); err != nil {
			return err
		}
		info, err := os.Lstat(filepath.Join(s.destination, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || (name != HostManagedFile && name != IdentityFile && !previous[name]) {
			return fmt.Errorf("refusing to replace unmanaged bundle entry %q", name)
		}
	}
	return nil
}
