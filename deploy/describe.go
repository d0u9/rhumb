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
	// Err is why the bundle cannot be built, when it cannot.
	Err error
}

// Describe says what Build would make of the instance m with opt, without
// reading or writing anything but the service definitions.
func Describe(m bundle.Manifest, opt Options) Description {
	if m.Container != nil {
		return Description{Manager: "docker compose"}
	}
	var d Description
	if m.Runtime != "host" {
		d.Err = fmt.Errorf("runs in %s, and its service holds no docker.yaml", m.Runtime)
		return d
	}
	d.Platform = platformFor(m, opt)
	mgr, err := managerFor(d.Platform)
	if err != nil {
		d.Err = err
		return d
	}
	d.Manager = mgr.name(Service{})
	svc, err := LoadService(m.Service, opt.Services)
	if err != nil {
		d.Err = err
		return d
	}
	d.Manager = mgr.name(svc)
	if err := mgr.check(svc, d.Platform); err != nil {
		d.Err = fmt.Errorf("service %q: %w", m.Service, err)
	}
	switch {
	case opt.Binary != "":
		d.Binary = "local " + opt.Binary
	case svc.Binary.Release != nil:
		r := svc.Binary.Release
		d.Binary = svc.Binary.Name + " " + r.Version + " release, downloaded "
		if downloadFor(m, opt) != DownloadBuild {
			d.Binary += "on the machine"
		} else {
			d.Binary += "now"
		}
		if _, err := r.URLFor(d.Platform); err != nil && d.Err == nil {
			d.Err = err
		}
	case svc.Binary.Apt != "":
		d.Binary = "apt package " + svc.Binary.Apt
	case svc.Binary.Path != "":
		d.Binary = svc.Binary.Path + " on the machine"
	}
	return d
}
