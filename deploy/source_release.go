package deploy

import (
	"path/filepath"
	"strings"
)

// releaseNow is a release downloaded into the bundle when it is built.
type releaseNow struct{ carried }

func (releaseNow) name() string { return SourceRelease }

func (r releaseNow) forDownload(mode string) (binarySource, error) {
	if mode == DownloadInstall {
		return releaseAtInstall{}, nil
	}
	return r, nil
}

func (releaseNow) check(svc Service, platform string, _ Options) error {
	_, err := svc.Binary.Release.URLFor(platform)
	return err
}

func (releaseNow) describe(svc Service) string {
	return svc.Binary.Name + " " + svc.Binary.Release.Version + " release, downloaded now"
}

func (releaseNow) artifact(svc Service, platform string, _ Options, work string, releases *releaseResolver) (string, error) {
	name := filepath.Join(work, svc.Binary.Name)
	return name, fetch(svc, platform, name, releases)
}

// releaseAtInstall is a release that ctl install downloads on the machine.
type releaseAtInstall struct{ carried }

func (releaseAtInstall) name() string { return "install-time release" }

func (r releaseAtInstall) forDownload(string) (binarySource, error) { return r, nil }

func (releaseAtInstall) check(svc Service, platform string, opt Options) error {
	return releaseNow{}.check(svc, platform, opt)
}

func (releaseAtInstall) describe(svc Service) string {
	return svc.Binary.Name + " " + svc.Binary.Release.Version + " release, downloaded on the machine"
}

func (releaseAtInstall) artifact(Service, string, Options, string, *releaseResolver) (string, error) {
	return "", nil
}

func (releaseAtInstall) install(svc Service, platform string) string {
	return releaseOnMachine(svc, platform)
}

func (releaseAtInstall) installsOnMachine() bool { return true }

func (r releaseNow) tool(b Binary, platform string, opt Options, work string, releases *releaseResolver) (string, error) {
	return r.artifact(Service{Binary: b}, platform, opt, work, releases)
}

func (releaseNow) pinned(b Binary) bool {
	r := b.Release
	location := r.URL
	if r.GitHub != "" && !strings.Contains(location, "://") {
		location = r.TagPattern() + "/" + location
	}
	return r.Version != "" && r.Version != "latest" && strings.Contains(location, "{version}")
}
