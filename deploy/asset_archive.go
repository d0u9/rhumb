package deploy

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/d0u9/rhumb/internal/relpath"
)

const (
	maxAssetDownload = 256 << 20
	maxAssetExpanded = 512 << 20
	maxAssetEntries  = 20_000
)

func unpackVerifiedAsset(client *http.Client, address, expected, dest string, overlay map[string]string) error {
	f, err := os.CreateTemp(filepath.Dir(dest), ".archive-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	sum := sha256.New()
	if err := receiveDownload(client, address, io.MultiWriter(f, sum), maxAssetDownload); err != nil {
		return err
	}
	if got := fmt.Sprintf("sha256:%x", sum.Sum(nil)); got != expected {
		return fmt.Errorf("archive SHA-256 mismatch: got %s, expected %s", got, expected)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return unpackAsset(f, dest, overlay)
}

func unpackAsset(r io.Reader, dest string, overlay map[string]string) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	defer gz.Close()
	root, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer root.Close()
	stream := &io.LimitedReader{R: gz, N: maxAssetExpanded + 1}
	tr := tar.NewReader(stream)
	claims := make(relpath.Tree)
	seen := make(map[string]bool)
	var expanded int64
	entries := 0
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		entries++
		if entries > maxAssetEntries {
			return fmt.Errorf("archive exceeds %d entries", maxAssetEntries)
		}
		if header.Size > maxAssetExpanded-expanded {
			return fmt.Errorf("expanded archive exceeds %d bytes", maxAssetExpanded)
		}
		expanded += header.Size
		if err := extractEntry(root, tr, header, claims, seen); err != nil {
			return err
		}
	}
	if _, err := io.Copy(io.Discard, stream); err != nil {
		return err
	}
	if stream.N == 0 {
		return fmt.Errorf("expanded archive exceeds %d bytes", maxAssetExpanded)
	}
	for target := range overlay {
		if err := claims.Add(target, false); err != nil {
			return err
		}
	}
	return nil
}

func extractEntry(root *os.Root, r io.Reader, h *tar.Header, claims relpath.Tree, seen map[string]bool) error {
	name := strings.TrimPrefix(h.Name, "./")
	directory := h.Typeflag == tar.TypeDir
	if directory {
		name = strings.TrimSuffix(name, "/")
		if h.Name == "." || h.Name == "./" {
			return nil
		}
	} else if h.Typeflag != tar.TypeReg {
		return fmt.Errorf("unsupported archive entry type for %q", h.Name)
	}
	if err := relpath.CheckPath(name); err != nil {
		return err
	}
	if seen[name] {
		return fmt.Errorf("duplicate archive entry %q", name)
	}
	seen[name] = true
	if err := claims.Add(name, directory); err != nil {
		return err
	}
	name = filepath.FromSlash(name)
	if directory {
		return root.MkdirAll(name, 0700)
	}
	if err := root.MkdirAll(filepath.Dir(name), 0700); err != nil {
		return err
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(f, r)
	closeErr := f.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}
