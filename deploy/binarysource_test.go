package deploy

import (
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/hostprogram"
	"gopkg.in/yaml.v3"
)

// Each source a definition can write, and --bin, plans the same program
// whether Describe or Build asks.
func TestBinarySourceForEachSource(t *testing.T) {
	const linux = "linux/amd64"
	for _, c := range []struct {
		name, binary, download, local string
		want, ctlSource               string
		carries                       bool
	}{
		{name: "release now", binary: "{name: example, release: {url: 'https://example.test/x-{version}-{target}.tar.gz', version: '1.0', targets: {linux/amd64: linux-amd64}}}", download: DownloadBuild,
			want: "example 1.0 release, downloaded now", ctlSource: "release", carries: true},
		{name: "release at install", binary: "{name: example, release: {url: 'https://example.test/x-{version}-{target}.tar.gz', version: '1.0', targets: {linux/amd64: linux-amd64}}}", download: DownloadInstall,
			want: "example 1.0 release, downloaded on the machine", ctlSource: "install-time release"},
		{name: "go", binary: "{name: example, go: {package: example.test/tool, version: v1.0.0}}", download: DownloadBuild,
			want: "example.test/tool@v1.0.0 built into the bundle", ctlSource: "go", carries: true},
		{name: "package", binary: "{name: example, package: app}", download: DownloadInstall,
			want: "system package app", ctlSource: "package"},
		{name: "path", binary: "{name: example, path: /opt/example/bin/example}", download: DownloadInstall,
			want: "/opt/example/bin/example on the machine", ctlSource: "path"},
		{name: "local", binary: "{name: example, package: app}", download: DownloadInstall, local: "/tmp/example",
			want: "local /tmp/example", ctlSource: "release", carries: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			var svc hostprogram.Service
			if err := yaml.Unmarshal([]byte("binary: "+c.binary), &svc); err != nil {
				t.Fatal(err)
			}
			opt := Options{Download: c.download, Binary: c.local, GoToolchain: "/opt/example/go/bin/go"}
			s, err := binarySourceFor(bundle.Manifest{}, svc, opt, linux)
			if err != nil {
				t.Fatal(err)
			}
			if s.describe(svc) != c.want || s.name() != c.ctlSource {
				t.Errorf("describe = %q, name = %q", s.describe(svc), s.name())
			}
			if carries := strings.HasPrefix(s.target(svc), `"$ROOT/bin/"`); carries != c.carries && c.ctlSource != "install-time release" {
				t.Errorf("target = %s", s.target(svc))
			}
			if (s.module(svc, linux) != "") != (c.ctlSource == "install-time release") {
				t.Error("module disagrees with the source")
			}
		})
	}
}

func TestGoSourceNeedsDownloadBuild(t *testing.T) {
	var svc hostprogram.Service
	if err := yaml.Unmarshal([]byte("binary: {name: example, go: {package: example.test/tool, version: v1.0.0}}"), &svc); err != nil {
		t.Fatal(err)
	}
	if _, err := binarySourceFor(bundle.Manifest{}, svc, Options{Download: DownloadInstall}, "linux/amd64"); err == nil {
		t.Fatal("go source accepted --download install")
	}
}
