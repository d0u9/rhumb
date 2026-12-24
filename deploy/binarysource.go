package deploy

import (
	"fmt"
	"path/filepath"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/hostprogram"
)

// binarySource is where a host bundle's program comes from: each source a
// host section can write, and a local --bin. Build, Describe and the
// ctl template ask it; none of them names a source.
type binarySource interface {
	// name is what ctl says the program comes from.
	name() string
	// externalExecutable identifies a program that must already exist.
	externalExecutable(hostprogram.Service) string
	usesPackage() bool
	// forDownload is the source as --download selects it: a release is
	// fetched now or on the machine; a built source needs build.
	forDownload(mode string) (binarySource, error)
	// check refuses what the source cannot give for platform.
	check(svc hostprogram.Service, platform string, opt Options) error
	// artifact writes the executable the bundle carries into work and
	// returns its path, or returns "" when the bundle carries none.
	artifact(svc hostprogram.Service, platform string, opt Options, work string, releases *releaseResolver) (string, error)
	// checkBundle refuses a bundle directory the source cannot rebuild.
	checkBundle(dst string, svc hostprogram.Service) error
	describe(svc hostprogram.Service) string
	// binDir is the shell expression for the program's directory.
	binDir(svc hostprogram.Service) string
	// target is the shell word naming the executable ctl installs or keeps,
	// or '' when ctl finds it on PATH.
	target(svc hostprogram.Service) string
	// install is the body of ctl's install_binary.
	install(svc hostprogram.Service, platform string) string
	// machineTools are what ctl install fetches or unpacks the program with.
	machineTools(svc hostprogram.Service) []machineTool
	// module is the part of ctl that downloads the program on the machine,
	// or "" when nothing is downloaded there.
	module(svc hostprogram.Service, platform string) string
}

// binarySources is every source a host section can write, by name.
var binarySources = map[string]binarySource{
	hostprogram.SourceRelease: releaseNow{},
	hostprogram.SourceGo:      goSource{},
	hostprogram.SourcePackage: packageSource{},
	hostprogram.SourcePath:    pathSource{},
}

// binarySourceFor is the deploy plan Describe and Build share.
func binarySourceFor(m bundle.Manifest, svc hostprogram.Service, opt Options, platform string) (binarySource, error) {
	if opt.Binary != "" {
		return localBinary{path: opt.Binary}, nil
	}
	mode := downloadFor(m, opt)
	if err := CheckDownload(mode); err != nil {
		return nil, err
	}
	s, ok := binarySources[svc.Source()]
	if !ok {
		return nil, fmt.Errorf("binary %q: no source named %q", svc.Binary.Name, svc.Source())
	}
	s, err := s.forDownload(mode)
	if err != nil {
		return nil, err
	}
	return s, s.check(svc, platform, opt)
}

// carried is what every source shares unless it says otherwise: the
// program is in the bundle's bin/, and ctl has nothing to fetch.
type carried struct{}

func (carried) externalExecutable(hostprogram.Service) string { return "" }
func (carried) usesPackage() bool                             { return false }

func (carried) check(hostprogram.Service, string, Options) error { return nil }
func (carried) checkBundle(string, hostprogram.Service) error    { return nil }
func (carried) binDir(hostprogram.Service) string                { return `"$ROOT/bin"` }
func (carried) target(svc hostprogram.Service) string {
	return `"$ROOT/bin/"` + shQuote(svc.Binary.Name)
}
func (carried) install(hostprogram.Service, string) string     { return ":" }
func (carried) module(hostprogram.Service, string) string      { return "" }
func (carried) machineTools(hostprogram.Service) []machineTool { return nil }

// localBinary is a program given with --bin, carried like a release.
type localBinary struct {
	carried
	path string
}

func (localBinary) name() string                               { return hostprogram.SourceRelease }
func (b localBinary) forDownload(string) (binarySource, error) { return b, nil }
func (b localBinary) describe(hostprogram.Service) string      { return "local " + b.path }
func (b localBinary) artifact(svc hostprogram.Service, _ string, _ Options, work string, _ *releaseResolver) (string, error) {
	name := filepath.Join(work, svc.Binary.Name)
	return name, copyFile(b.path, name, 0o755)
}
