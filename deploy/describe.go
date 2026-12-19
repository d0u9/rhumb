package deploy

import (
	"fmt"

	"github.com/d0u9/rhumb/bundle"
)

// Description is what building an instance's bundle would make, said
// before anything is built or downloaded.
type Description struct {
	// Manager is what runs the program.
	Manager string
	// Platform is the GOOS/GOARCH the bundle is for; empty for a container.
	Platform string
	// Binary says where the program comes from; empty for a container.
	Binary string
	// Plan lists proposed host changes before inspection on the destination.
	Plan []string
	// Err is why the bundle cannot be built, when it cannot.
	Err error
}

// Describe says what Build would make of the instance m with opt, without
// reading or writing anything but the service definitions.
func Describe(m bundle.Manifest, opt Options) Description {
	rt, err := runtimeFor(m)
	if err != nil {
		return Description{Err: fmt.Errorf("runs in %s, and %w", m.Runtime, err)}
	}
	return rt.describe(m, opt)
}
