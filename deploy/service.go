package deploy

import (
	"errors"
	"fmt"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/hostprogram"
	"github.com/d0u9/rhumb/internal/platform"
)

// hostService is the definition m carries, checked: a manifest may have been
// written or changed by hand.
func hostService(m bundle.Manifest) (hostprogram.Service, error) {
	if m.Host == nil {
		return hostprogram.Service{}, errNoSection(platform.Host)
	}
	if err := m.Host.Check(); err != nil {
		return hostprogram.Service{}, fmt.Errorf("service %q: %w", m.Service, err)
	}
	return *m.Host, nil
}

// resolveRelease fills a "latest" version in from GitHub.
func resolveRelease(r hostprogram.Release, releases *releaseResolver) (hostprogram.Release, error) {
	if r.Version != "latest" {
		return r, nil
	}
	if r.GitHub == "" {
		return r, errors.New("release: version latest needs github")
	}
	rel, err := releases.get(r.GitHub, "latest")
	if err != nil {
		return r, err
	}
	version, err := r.VersionAtTag(rel.Tag)
	if err != nil {
		return r, err
	}
	r.Version = version
	return r, nil
}
