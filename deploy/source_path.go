package deploy

import (
	"fmt"
	"os"
	"path"
	"path/filepath"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/hostprogram"
)

// pathSource is a program already on the machine; the bundle carries none.
type pathSource struct{ carried }

func (pathSource) name() string                               { return hostprogram.SourcePath }
func (p pathSource) forDownload(string) (binarySource, error) { return p, nil }
func (pathSource) describe(svc hostprogram.Service) string {
	return svc.Binary.Path + " on the machine"
}
func (pathSource) binDir(svc hostprogram.Service) string { return shQuote(path.Dir(svc.Binary.Path)) }
func (pathSource) target(svc hostprogram.Service) string { return shQuote(svc.Binary.Path) }
func (pathSource) artifact(hostprogram.Service, string, Options, string, *releaseResolver) (string, error) {
	return "", nil
}

// checkBundle refuses to rebuild a bundle whose bin/ holds the installed
// program itself: replacing bin/ would remove it.
func (pathSource) checkBundle(dst string, svc hostprogram.Service) error {
	bin, err := filepath.Abs(filepath.Join(dst, bundle.RuntimeDir, "bin"))
	if err != nil {
		return err
	}
	if physical := resolvedBinaryPath(bin); physical != "" {
		bin = physical
	}
	for _, name := range []string{svc.Binary.Path, resolvedBinaryPath(svc.Binary.Path)} {
		if name == "" {
			continue
		}
		absolute, err := filepath.Abs(name)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(bin, absolute)
		if err == nil && filepath.IsLocal(rel) {
			if _, err := os.Lstat(name); err == nil {
				return fmt.Errorf("rebuilding here would remove the installed executable %s; build into a separate directory", svc.Binary.Path)
			}
		}
	}
	return nil
}

func resolvedBinaryPath(name string) string {
	resolved, _ := filepath.EvalSymlinks(name)
	return resolved
}

func (pathSource) externalExecutable(s hostprogram.Service) string { return s.Binary.Path }
