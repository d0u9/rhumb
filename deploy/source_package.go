package deploy

import (
	"fmt"

	"github.com/d0u9/rhumb/internal/hostprogram"
)

// packageSource resolves the executable after the shared package transaction.
type packageSource struct{ carried }

func (packageSource) name() string                               { return hostprogram.SourcePackage }
func (a packageSource) forDownload(string) (binarySource, error) { return a, nil }
func (packageSource) describe(svc hostprogram.Service) string {
	return "system package " + svc.Binary.Package
}
func (packageSource) target(hostprogram.Service) string { return "''" }
func (packageSource) artifact(hostprogram.Service, string, Options, string, *releaseResolver) (string, error) {
	return "", nil
}

func (packageSource) binDir(svc hostprogram.Service) string {
	return `$(dirname "$(command -v ` + shQuote(svc.Binary.Name) + ` || echo /nonexistent/x)")`
}

func (packageSource) install(svc hostprogram.Service, _ string) string {
	name := shQuote(svc.Binary.Name)
	return fmt.Sprintf(`program=$(command -v %s) || program=
 if [ ! -f "$program" ] || [ ! -x "$program" ]; then
  printf 'Package did not provide executable %%s. Check the package and PATH.\n' %s >&2
  exit 1
 fi
 BIN=$(dirname "$program")`, name, name)
}

func (packageSource) usesPackage() bool { return true }
