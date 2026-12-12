package deploy

import "fmt"

// aptSource is a package ctl install installs with apt.
type aptSource struct{ carried }

func (aptSource) name() string                               { return SourceApt }
func (a aptSource) forDownload(string) (binarySource, error) { return a, nil }
func (aptSource) describe(svc Service) string                { return "apt package " + svc.Binary.Apt }
func (aptSource) target(Service) string                      { return "''" }
func (aptSource) artifact(Service, string, Options, string, *releaseResolver) (string, error) {
	return "", nil
}

func (aptSource) binDir(svc Service) string {
	return `$(dirname "$(command -v ` + shQuote(svc.Binary.Name) + ` || echo /nonexistent/x)")`
}

func (aptSource) install(svc Service, _ string) string {
	name := shQuote(svc.Binary.Name)
	return fmt.Sprintf(`if ! command -v %s >/dev/null 2>&1; then
		apt-get update
		apt-get install -y %s
	fi
	program=$(command -v %s) || program=
	if [ ! -f "$program" ] || [ ! -x "$program" ]; then
		printf 'Package did not provide executable %%s. Install it on PATH and run ./ctl install again.\n' %s >&2
		exit 1
	fi
	BIN=$(dirname "$program")`, name, shQuote(svc.Binary.Apt), name, name)
}
