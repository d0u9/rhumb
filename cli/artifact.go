package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/d0u9/rhumb/engine"
)

func artifactExport(_ io.Reader, out io.Writer, args []string, flags Flags, s Settings) error {
	if len(args) != 2 || !strings.HasPrefix(args[0], "node:") {
		return errors.New("expected node:<id> <artifact>")
	}
	dir, archive := flags.Path("to"), flags.Path("zip")
	if (dir == "") == (archive == "") || dir == "-" || archive == "-" {
		return errors.New("specify one new destination with --to or --zip")
	}
	loaded, err := LoadValid(Settings{Root: s.Root})
	if err != nil {
		return err
	}
	files, err := loaded.ArtifactFiles(s.Root, s.Secrets, strings.TrimPrefix(args[0], "node:"), args[1])
	if err != nil {
		return err
	}
	if archive != "" {
		err = publishZip(files, archive, false)
	} else {
		err = publishArtifact(dir, files)
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "Exported %d files.\n", len(files))
	return err
}

func publishArtifact(dir string, files []engine.File) error {
	dir = filepath.Clean(dir)
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	for _, f := range files {
		if err := writeExport(filepath.Join(dir, f.Path), f.Bytes, f.Mode(), false); err != nil {
			return fmt.Errorf("incomplete artifact in %s: %w", dir, err)
		}
	}
	return nil
}
