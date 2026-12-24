package deploy

import (
	_ "embed"
	"strings"

	"github.com/d0u9/rhumb/internal/hostprogram"
)

// ctlBin is the part of ctl that downloads and replaces the program. It is
// plain shell, written into ctl as it is, below the variables it reads.
//
//go:embed ctl_bin.sh
var ctlBin string

// binModule is ctlBin with the variables that say what svc declares.
func binModule(svc hostprogram.Service, platform string) string {
	rel := *svc.Binary.Release
	version := rel.Version
	rel.Version = "{version}"      // ctl fills it in once it knows it.
	url, _ := rel.URLFor(platform) // Build validated this release and platform.
	member := ""
	if rel.Archive() {
		member = rel.MemberFor(platform, svc.Binary.Name)
	}
	return strings.Join([]string{
		"BIN_VERSION=" + shQuote(version),
		"BIN_URL=" + shQuote(url),
		"BIN_MEMBER=" + shQuote(member),
		"BIN_TAG=" + shQuote(rel.TagPattern()),
		"BIN_LATEST=" + shQuote("https://api.github.com/repos/"+rel.GitHub+"/releases/latest"),
		strings.TrimSuffix(ctlBin, "\n"),
	}, "\n")
}
