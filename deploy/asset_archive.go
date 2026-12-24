package deploy

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"io"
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

func prepareArchive(a ReleaseAsset, r *releaseResolver, dest string, local *assetOverride) (ResolvedAsset, error) {
	if local != nil {
		f, err := os.Open(local.path)
		if err != nil {
			return ResolvedAsset{}, err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return ResolvedAsset{}, err
		}
		if !info.Mode().IsRegular() {
			return ResolvedAsset{}, fmt.Errorf("asset override must be a regular file")
		}
		item := ResolvedAsset{Name: a.ArchiveName(), Destination: a.Destination, Source: AssetSourceLocal}
		item.Digest, err = unpackVerifiedAsset(dest, local.digest, a.Overlay, func(w io.Writer) error {
			n, err := io.Copy(w, io.LimitReader(f, maxAssetDownload+1))
			if n > maxAssetDownload {
				return fmt.Errorf("archive exceeds %d bytes", maxAssetDownload)
			}
			return err
		})
		if err == nil {
			local.digest = item.Digest
		}
		return item, err
	}
	item, address, err := resolveAsset(a, r)
	if err != nil {
		return item, err
	}
	_, err = unpackVerifiedAsset(dest, item.Digest, a.Overlay, func(w io.Writer) error {
		return receiveDownload(r.client, address, w, maxAssetDownload)
	})
	return item, err
}

func unpackVerifiedAsset(dest, expected string, overlay map[string]string, receive func(io.Writer) error) (string, error) {
	f, err := os.CreateTemp(filepath.Dir(dest), ".archive-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	sum := sha256.New()
	if err := receive(io.MultiWriter(f, sum)); err != nil {
		return "", err
	}
	got := fmt.Sprintf("sha256:%x", sum.Sum(nil))
	if expected != "" && got != expected {
		return "", fmt.Errorf("archive SHA-256 mismatch: got %s, expected %s", got, expected)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	return got, unpackAsset(f, dest, overlay)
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
