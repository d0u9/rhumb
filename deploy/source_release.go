package deploy

import (
	"path/filepath"
	"strings"

	"github.com/d0u9/rhumb/internal/hostprogram"
)

// releaseNow is a release downloaded into the bundle when it is built.
type releaseNow struct{ carried }

func (releaseNow) name() string { return hostprogram.SourceRelease }

func (r releaseNow) forDownload(mode string) (binarySource, error) {
	if mode == DownloadInstall {
		return releaseAtInstall{}, nil
	}
	return r, nil
}

func (releaseNow) check(svc hostprogram.Service, platform string, _ Options) error {
	_, err := svc.Binary.Release.URLFor(platform)
	return err
}

func (releaseNow) describe(svc hostprogram.Service) string {
	return svc.Binary.Name + " " + svc.Binary.Release.Version + " release, downloaded now"
}

func (releaseNow) artifact(svc hostprogram.Service, platform string, _ Options, work string, releases *releaseResolver) (string, error) {
	name := filepath.Join(work, svc.Binary.Name)
	return name, fetch(svc, platform, name, releases)
}

// releaseAtInstall is a release that ctl install downloads on the machine.
type releaseAtInstall struct{ carried }

func (releaseAtInstall) name() string { return "install-time release" }

func (r releaseAtInstall) forDownload(string) (binarySource, error) { return r, nil }

func (releaseAtInstall) check(svc hostprogram.Service, platform string, opt Options) error {
	return releaseNow{}.check(svc, platform, opt)
}

func (releaseAtInstall) describe(svc hostprogram.Service) string {
	return svc.Binary.Name + " " + svc.Binary.Release.Version + " release, downloaded on the machine"
}

func (releaseAtInstall) artifact(hostprogram.Service, string, Options, string, *releaseResolver) (string, error) {
	return "", nil
}

func (releaseAtInstall) machineTools(svc hostprogram.Service) []machineTool {
	return downloadTools(*svc.Binary.Release)
}

func (releaseAtInstall) module(svc hostprogram.Service, platform string) string {
	return binModule(svc, platform)
}

func (r releaseNow) tool(b hostprogram.Binary, platform string, opt Options, work string, releases *releaseResolver) (string, error) {
	return r.artifact(hostprogram.Service{Program: hostprogram.Program{Binary: b}}, platform, opt, work, releases)
}

func (releaseNow) pinned(b hostprogram.Binary) bool {
	r := b.Release
	location := r.URL
	if r.GitHub != "" && !strings.Contains(location, "://") {
		location = r.TagPattern() + "/" + location
	}
	return r.Version != "" && r.Version != "latest" && strings.Contains(location, "{version}")
}
