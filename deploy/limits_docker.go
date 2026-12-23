package deploy

import (
	"fmt"
	"strings"

	"github.com/d0u9/rhumb/bundle"
)

// checkContainerLimits returns why a container cannot be held to m's
// limits, or nil.
func checkContainerLimits(m bundle.Manifest) error {
	if finite := m.Limits.Finite(); len(finite) > 0 {
		return fmt.Errorf("limits %s: not supported by container bundles yet", strings.Join(finite, ", "))
	}
	return nil
}
