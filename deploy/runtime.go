package deploy

import (
	"errors"

	"github.com/d0u9/rhumb/bundle"
)

type bundleRuntime interface {
	describe(m bundle.Manifest, opt Options) Description
	build(m bundle.Manifest, src, dst string, opt Options) error
}

// runtimeFor selects how a manifest's bundle runs.
func runtimeFor(m bundle.Manifest) (bundleRuntime, error) {
	switch {
	case m.Container != nil:
		return containerRuntime{}, nil
	case m.Runtime == "host":
		return hostRuntime{}, nil
	default:
		return nil, errors.New("its service holds no docker.yaml")
	}
}
