//go:build !darwin && !linux && !freebsd && !openbsd && !netbsd && !dragonfly

package deploy

import (
	"errors"
	"os"
)

func lockBundleDirectory(_, _ string) (*os.File, error) {
	return nil, errors.New("bundle publication locks are unavailable on this build platform")
}
