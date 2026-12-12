package deploy

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"

	"github.com/d0u9/rhumb/bundle"
)

// BuildTarget maps one existing export to a bundle destination.
type BuildTarget struct{ Source, Destination string }

// BuildResult reports the release assets actually written to a destination.
type BuildResult struct {
	Destination string
	Assets      []ResolvedAsset
}

type stagedBundle struct {
	destination, work, payload, lock string
	managed                          []string
	assets                           []ResolvedAsset
	keepBackup                       bool
}

// BuildAll prepares every target before publishing any. A publication failure
// restores the managed paths of that target and returns earlier successes.
func BuildAll(targets []BuildTarget, opt Options) ([]BuildResult, error) {
	return buildAll(targets, opt, newReleaseResolver())
}

func buildAll(targets []BuildTarget, opt Options, releases *releaseResolver) ([]BuildResult, error) {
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
		if err := s.prepare(target.Source, opt, prefix, tool, releases); err != nil {
			return nil, targetError(s.destination, len(targets), err)
		}
	}
	var results []BuildResult
	for i, s := range stages {
		if err := s.publish(); err != nil {
			return results, targetError(s.destination, len(targets), err)
		}
		results = append(results, BuildResult{targets[i].Destination, s.assets})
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
	if err := os.MkdirAll(parent, 0700); err != nil {
		return nil, err
	}
	lock := filepath.Join(parent, "."+filepath.Base(dst)+".rhumb-lock")
	if err := os.Mkdir(lock, 0700); err != nil {
		return nil, fmt.Errorf("acquiring bundle lock %s (another build is running, or one stopped without removing it): %w", lock, err)
	}
	work, err := os.MkdirTemp(parent, ".rhumb-build-*")
	if err != nil {
		os.Remove(lock)
		return nil, err
	}
	s := &stagedBundle{destination: dst, work: work, payload: filepath.Join(work, "bundle"), lock: lock}
	if err := os.Mkdir(s.payload, 0700); err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

func (s *stagedBundle) close() {
	if !s.keepBackup {
		os.RemoveAll(s.work)
	}
	os.Remove(s.lock)
}

func (s *stagedBundle) prepare(src string, opt Options, prefix, tool string, releases *releaseResolver) error {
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
	if err := m.CheckFiles(); err != nil {
		return err
	}
	rt, err := runtimeFor(m)
	if err != nil {
		return fmt.Errorf("%s/%s runs in %s and its manifest has no container: %w", m.Node, m.Instance, m.Runtime, err)
	}
	return rt.build(m, src, s, opt, prefix, tool, releases)
}

type bundleMove struct{ from, to string }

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
	var moves []bundleMove
	for _, name := range s.managed {
		for _, move := range []bundleMove{
			{filepath.Join(s.destination, name), filepath.Join(backup, name)},
			{filepath.Join(s.payload, name), filepath.Join(s.destination, name)},
		} {
			if _, err := os.Lstat(move.from); errors.Is(err, fs.ErrNotExist) {
				continue
			} else if err != nil {
				return s.restore(moves, err)
			}
			if err := os.Rename(move.from, move.to); err != nil {
				return s.restore(moves, err)
			}
			moves = append(moves, move)
		}
	}
	return nil
}

func (s *stagedBundle) restore(moves []bundleMove, failure error) error {
	for _, move := range slices.Backward(moves) {
		if err := os.Rename(move.to, move.from); err != nil {
			s.keepBackup = true
			failure = errors.Join(failure, fmt.Errorf("restoring %s: %w (recovery files in %s)", move.from, err, s.work))
		}
	}
	return failure
}
