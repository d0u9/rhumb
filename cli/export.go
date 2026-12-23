package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/publish"
)

// FileTarget addresses children of a directory, or the target itself for an empty name.
type FileTarget interface {
	Existing(files []engine.File) ([]string, error)
	WriteFiles(ctx context.Context, files []engine.File, overwrite bool) error
}

type LocalTarget string

func (d LocalTarget) path(name string) string {
	if name == "" {
		return string(d)
	}
	return filepath.Join(string(d), name)
}

func (d LocalTarget) Exists(name string) (bool, error) {
	_, err := os.Lstat(d.path(name))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// ExportFolder renders every checked instance and publishes each as its own
// file under destDir, each through publish.Create — checked, synced and
// linked to its final name, so destDir never holds a half-written result. It
// refuses if any target of destDir already exists, unless overwrite says the
// caller asked for those files to be replaced.
func ExportFolder(m engine.Renderer, instances []string, destDir string, overwrite bool) error {
	files, err := m.ExportFiles(instances)
	if err != nil {
		return err
	}
	return LocalTarget(destDir).WriteFiles(context.Background(), files, overwrite)
}

func (d LocalTarget) WriteFiles(ctx context.Context, files []engine.File, overwrite bool) error {
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := d.Write(f.Path, f.Bytes, f.Mode(), overwrite); err != nil {
			return err
		}
	}
	return nil
}

// Write publishes one export file. Overwriting is publish.ReplaceMode: the
// same temporary file in the same directory, renamed over the old one, so a
// reader sees either the old file or the new one and never a partial file.
func (d LocalTarget) Write(name string, data []byte, mode os.FileMode, overwrite bool) error {
	path := d.path(name)
	if !overwrite {
		return publish.Create(path, data, mode, 0o700)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return publish.ReplaceMode(path, data, mode)
}

// ExistingOf is every path of a rendered export that is already on disk,
// relative to destDir and in the order the export writes them. It is what a
// confirmation needs before it can ask about overwriting.
func ExistingOf(files []engine.File, destDir string) []string {
	existing, _ := LocalTarget(destDir).Existing(files)
	return existing
}

func (d LocalTarget) Existing(files []engine.File) ([]string, error) {
	var existing []string
	for _, f := range files {
		ok, err := d.Exists(f.Path)
		if err != nil {
			return nil, err
		}
		if ok {
			existing = append(existing, f.Path)
		}
	}
	return existing, nil
}

// ExportZip renders every checked instance into one .zip archive, built
// entirely in memory before anything is written, and publishes it to
// zipPath through publish.Create, or over an existing archive when overwrite
// says the caller asked for that.
func ExportZip(m engine.Renderer, instances []string, zipPath string, overwrite bool) error {
	files, err := m.ExportFiles(instances)
	if err != nil {
		return err
	}

	return publishZip(context.Background(), files, LocalTarget(zipPath), overwrite)
}
func publishZip(ctx context.Context, files []engine.File, target FileTarget, overwrite bool) error {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		// The header rather than Create, so the execute bit survives
		// the archive: a script extracted without it is a script the
		// person has to chmod before the deployment it belongs to runs.
		header := &zip.FileHeader{Name: filepath.ToSlash(f.Path), Method: zip.Deflate}
		header.SetMode(f.Mode())
		w, err := zw.CreateHeader(header)
		if err != nil {
			return fmt.Errorf("zip: %s: %w", f.Path, err)
		}
		if _, err := w.Write(f.Bytes); err != nil {
			return fmt.Errorf("zip: %s: %w", f.Path, err)
		}
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("zip: %w", err)
	}

	return target.WriteFiles(ctx, []engine.File{{Bytes: buf.Bytes()}}, overwrite)
}
