package deploy

import (
	"fmt"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/platform"
)

// buildSources is the acquisition state owned by one build batch.
type buildSources struct {
	releases *releaseResolver
	assets   map[string]*assetOverride
}

type bundleRuntime interface {
	supports(bundle.Manifest) bool
	describe(m bundle.Manifest, opt Options) Description
	// build reads prefix and tool, which Build checked, never the unchecked
	// ones in opt.
	build(m bundle.Manifest, src string, staged *stagedBundle, opt Options, prefix, tool string, sources buildSources) error
}

// errNoSection is a manifest without what its runtime needs.
func errNoSection(section string) error {
	return fmt.Errorf("its service has no %s section in deploy.yaml; if it has one now, export it again", section)
}

// Container bundles take precedence when a manifest has container data.
var bundleRuntimes = []bundleRuntime{containerRuntime{}, hostRuntime{}}

func runtimeFor(m bundle.Manifest) (bundleRuntime, error) {
	for _, runtime := range bundleRuntimes {
		if runtime.supports(m) {
			return runtime, nil
		}
	}
	section := "container"
	if m.Runtime == platform.Host {
		section = "host"
	}
	return nil, errNoSection(section)
}
