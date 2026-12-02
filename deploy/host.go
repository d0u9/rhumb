package deploy

import (
	"bytes"
	"cmp"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"text/template"

	"github.com/d0u9/rhumb/bundle"
)

type hostRuntime struct{}

func (hostRuntime) supports(m bundle.Manifest) bool { return m.Runtime == "host" }

func (hostRuntime) build(m bundle.Manifest, src, dst string, opt Options, prefix, tool string) error {
	platform := platformFor(m, opt)
	mgr, err := managerFor(platform)
	if err != nil {
		return err
	}
	svc, err := LoadService(m.Service, opt.Services)
	if err != nil {
		return err
	}
	if err := mgr.check(svc, platform); err != nil {
		return fmt.Errorf("service %q: %w", m.Service, err)
	}
	download := downloadFor(m, opt)
	source := svc.Source()
	if source == SourceRelease && opt.Binary == "" && download == DownloadInstall {
		source = sourceReleaseOnMachine
		if _, err := svc.Binary.Release.URLFor(platform); err != nil {
			return err
		}
	}
	label := Label(m, prefix)
	if err := checkReplace(dst, m, label, opt.Relabel && mgr.relabel()); err != nil {
		return err
	}

	if err := stageHostFiles(m, src, dst, opt.Services); err != nil {
		return err
	}
	bin := filepath.Join(dst, "bin", svc.Binary.Name)
	switch {
	case opt.Binary != "":
		source = SourceRelease // carried in the bundle like a release
		err = copyFile(opt.Binary, bin, 0o755)
	case source == SourceRelease && download == DownloadBuild:
		err = fetch(svc, platform, bin)
	case source == SourceRelease:
		err = fmt.Errorf("download %q is not %s or %s", download, DownloadBuild, DownloadInstall)
	}
	if err != nil {
		return err
	}
	ctl, err := mgr.ctl(newHostCtl(m, svc, label, source, platform, opt.InstallRoot, tool, mgr))
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dst, "ctl"), ctl, 0o755)
}

// platformFor is the GOOS/GOARCH a host bundle is for: the builder's
// choice, else the node's, else the building machine's.
func platformFor(m bundle.Manifest, opt Options) string {
	return cmp.Or(opt.Platform, m.Platform, runtime.GOOS+"/"+runtime.GOARCH)
}

// downloadFor is when a release is downloaded: the builder's choice, else
// the node's, else on the machine.
func downloadFor(m bundle.Manifest, opt Options) string {
	return cmp.Or(opt.Download, m.Download, DownloadInstall)
}

func stageHostFiles(m bundle.Manifest, src, dst, services string) error {
	for _, d := range []string{"bin", "conf"} {
		if err := os.RemoveAll(filepath.Join(dst, d)); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Join(dst, "conf"), 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dst, "bin"), 0o755); err != nil {
		return err
	}
	for _, f := range m.Files {
		mode := os.FileMode(0o600)
		if f.Executable {
			mode = 0o700
		}
		if err := copyFile(filepath.Join(src, f.Path), filepath.Join(dst, "conf", f.Path), mode); err != nil {
			return err
		}
	}
	if err := copyFile(filepath.Join(src, bundle.ManifestFile), filepath.Join(dst, bundle.ManifestFile), 0o600); err != nil {
		return err
	}
	ships, err := shipped(m.Service, services)
	if err != nil {
		return err
	}
	for name, data := range ships {
		if err := os.WriteFile(filepath.Join(dst, "bin", name), data, 0o755); err != nil {
			return err
		}
	}
	return nil
}

func (hostRuntime) describe(m bundle.Manifest, opt Options) Description {
	var d Description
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

// manager is a host service manager: everything that differs between the
// systems a host bundle registers with. Each lives in its own file; generic
// code reaches it only through managerFor.
type manager interface {
	// name is Description.Manager.
	name(svc Service) string
	// check returns why the manager cannot run svc on platform, or nil.
	// It is the one list of refusals; Build and Describe both use it.
	check(svc Service, platform string) error
	// defaultDir is the shell word ctl sets DIR to when the manifest names
	// no dir; root is Options.InstallRoot.
	defaultDir(m bundle.Manifest, root string) string
	// relabel reports whether Options.Relabel may replace a bundle built
	// under another label prefix.
	relabel() bool
	// ctl renders the bundle's control script.
	ctl(h hostCtl) ([]byte, error)
}

var hostManagers = map[string]manager{
	"linux":  systemdManager{},
	"darwin": launchdManager{},
}

// managerFor is the manager of platform's GOOS.
func managerFor(platform string) (manager, error) {
	goos, _, _ := strings.Cut(platform, "/")
	if mgr, ok := hostManagers[goos]; ok {
		return mgr, nil
	}
	return nil, fmt.Errorf("platform %s has no service manager rhumb registers with", platform)
}

// hostCtl holds the values shared by host control scripts, computed once.
type hostCtl map[string]any

func executeHost(t *template.Template, h hostCtl) ([]byte, error) {
	var out bytes.Buffer
	err := t.Execute(&out, h)
	return out.Bytes(), err
}

func newHostCtl(m bundle.Manifest, svc Service, label, source, platform, root, tool string, mgr manager) hostCtl {
	args := make([]string, len(svc.Command))
	for i, a := range svc.Command {
		args[i] = shellArg(a)
	}
	envFiles := make([]string, len(svc.EnvFiles))
	for i, f := range svc.EnvFiles {
		envFiles[i] = shellArg("{conf}/" + f)
	}
	dir := mgr.defaultDir(m, root)
	if m.Dir != "" {
		dir = shQuote(m.Dir)
	}
	schedule := ""
	if svc.Schedule != "" {
		schedule = shQuote(svc.Schedule)
	}
	return hostCtl{
		"Tool": tool, "Writer": toolWriter(tool), "BundleKey": toolBundleKey(tool),
		"M": m, "Label": label, "Args": strings.Join(args, " "), "Expose": strings.Join(svc.Expose, " "),
		"EnvFiles": strings.Join(envFiles, " "), "Source": source,
		"Capabilities": strings.Join(svc.Capabilities, " "),
		"Requires":     strings.Join(svc.Requires, " "),
		"HookStart":    shellArgs(svc.Hooks.Start), "HookStop": shellArgs(svc.Hooks.Stop),
		"Notice": shellArgs(svc.Notice),
		"Dir":    dir, "SelfSigned": selfSigned(m, svc), "BinDir": binDir(svc, source), "InstallBinary": installBinary(svc, source, platform),
		"Schedule": schedule,
	}
}

// selfSigned is the body of ctl's self_signed: what makes the service's
// self-signed pair when the configuration names it and it is missing.
func selfSigned(m bundle.Manifest, svc Service) string {
	c := svc.SelfSigned
	if c == nil {
		return ":"
	}
	var names []string
	seen := map[string]bool{}
	for _, p := range m.Ports {
		if p.Published != "" && !seen[p.Published] {
			seen[p.Published] = true
			names = append(names, p.Published)
		}
	}
	if len(names) == 0 {
		names = []string{m.Instance}
	}
	san := make([]string, len(names))
	for i, n := range names {
		san[i] = "DNS:" + n
	}
	cert, key := `"$DIR/var/"`+shQuote(c.Cert), `"$DIR/var/"`+shQuote(c.Key)
	return strings.Join([]string{
		`[ -e ` + cert + ` ] && return 0`,
		`grep -rqF "$DIR/var/"` + shQuote(c.Cert) + ` "$DIR/conf" || return 0`,
		`command -v openssl >/dev/null 2>&1 || { echo "making the self-signed certificate needs openssl" >&2; exit 1; }`,
		`mkdir -p "$(dirname ` + cert + `)" "$(dirname ` + key + `)"`,
		`openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 3650 -subj ` + shQuote("/CN="+names[0]) + ` -addext ` + shQuote("subjectAltName="+strings.Join(san, ",")) + ` -keyout ` + key + ` -out ` + cert + ` 2>/dev/null`,
		`chmod 600 ` + key,
		`chown "$OWNER:$GROUP" ` + cert + ` ` + key + ` 2>/dev/null || true`,
		`echo "made a self-signed certificate for ` + strings.Join(names, ", ") + `; its pin:"`,
		`openssl x509 -in ` + cert + ` -noout -fingerprint -sha256 | cut -d= -f2`,
	}, "\n\t")
}

// binDir is the shell expression ctl sets BIN to: the directory the
// program is in on the machine.
func binDir(svc Service, source string) string {
	switch source {
	case SourcePath:
		return shQuote(path.Dir(svc.Binary.Path))
	case SourceApt:
		return `$(dirname "$(command -v ` + shQuote(svc.Binary.Name) + ` || echo /nonexistent/x)")`
	}
	return `"$DIR/bin"`
}

// installBinary is the body of ctl's install_binary: what puts the program
// on the machine when the bundle does not carry it.
func installBinary(svc Service, source, platform string) string {
	name := shQuote(svc.Binary.Name)
	src := svc.Binary
	switch source {
	case SourcePath:
		return fmt.Sprintf("[ -x %s ] || { echo \"%s is not on this machine\" >&2; exit 1; }", shQuote(src.Path), strings.ReplaceAll(src.Path, `"`, ""))
	case SourceApt:
		return fmt.Sprintf("command -v %s >/dev/null 2>&1 || { apt-get update && apt-get install -y %s; }\n\tBIN=%s", name, shQuote(src.Apt), binDir(svc, source))
	case sourceReleaseOnMachine:
		return releaseOnMachine(svc, platform)
	}
	return ":"
}

// sourceReleaseOnMachine is a release that ctl install downloads.
const sourceReleaseOnMachine = "install-time release"

// releaseOnMachine is the shell that downloads the release on the machine
// and unpacks the binary into bin/. "latest" is looked up there, when
// installing; a binary already in bin/ is kept.
func releaseOnMachine(svc Service, platform string) string {
	rel := *svc.Binary.Release
	const mark = "@RHUMB_VERSION@"
	version := shQuote(rel.Version)
	if rel.Version == "latest" {
		prefix, suffix, _ := strings.Cut(rel.TagPattern(), "{version}")
		version = `$(TAG=$(curl -fsSL https://api.github.com/repos/` + rel.GitHub + `/releases/latest | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' | head -n 1); TAG=${TAG#` + shQuote(prefix) + `}; printf %s "${TAG%` + shQuote(suffix) + `}")`
	}
	rel.Version = mark
	url, _ := rel.URLFor(platform) // Build validated this release and platform.
	url = strings.ReplaceAll(shQuote(url), mark, `'"$VERSION"'`)
	name := shQuote(svc.Binary.Name)
	member := strings.ReplaceAll(shQuote(rel.MemberFor(platform, svc.Binary.Name)), mark, `'"$VERSION"'`)
	unpack := `tar -xf "$tmp/archive" -C "$tmp" ` + member + ` && mv "$tmp/"` + member + ` "$tmp/"` + name
	if rel.Member == "" {
		unpack = `tar -xf "$tmp/archive" -C "$tmp" ` + name
	}
	if !rel.Archive() {
		unpack = `mv "$tmp/archive" "$tmp/"` + name
	}
	return strings.Join([]string{
		`[ -x "$DIR/bin/"` + name + ` ] && return 0`,
		`command -v curl >/dev/null 2>&1 || { echo "downloading the release needs curl" >&2; exit 1; }`,
		`VERSION=` + version,
		`[ -n "$VERSION" ] || { echo "could not look up the latest release" >&2; exit 1; }`,
		`tmp=$(mktemp -d)`,
		`curl -fsSL ` + url + ` -o "$tmp/archive"`,
		unpack,
		`mkdir -p "$DIR/bin" && install -m 755 "$tmp/"` + name + ` "$DIR/bin/"` + name,
		`rm -rf "$tmp"`,
		`echo "installed ` + svc.Binary.Name + ` $VERSION"`,
	}, "\n\t")
}

const hostShell = `{{define "requires"}}requires() {
	for p in {{.Requires}}; do
		command -v "$p" >/dev/null 2>&1 || { echo "this bundle needs $p on \$PATH; install it and run ./ctl install again" >&2; exit 1; }
	done
}{{end}}
{{define "notice"}}notice() {
	set -- {{.Notice}}
	[ $# -gt 0 ] && [ -x "$1" ] || return 0
	"$@" || true
}{{end}}
{{define "install_binary"}}install_binary() {
	{{.InstallBinary}}
}{{end}}
{{define "self_signed"}}self_signed() {
	{{.SelfSigned}}
}{{end}}
{{define "command_line"}}command_line() { set -- {{.Args}}; for a; do printf '%s\n' "$a"; done; }{{end}}
{{define "unlink_shims"}}unlink_shims() {
	for name in $EXPOSE; do
		shim="$SHIMS/$name"
		if [ -f "$shim" ] && grep -qxF "$MARK" "$shim"; then rm -f "$shim"; fi
	done
}{{end}}
{{define "link"}}link() {
{{if .SystemOwner}}	[ -n "$EXPOSE" ] || return 0
{{end}}{{if .SystemOwner}}	install -d -o "$OWNER" -g "$GROUP" "$SHIMS"{{else}}	mkdir -p "$SHIMS"{{end}}
	for name in $EXPOSE; do
		shim="$SHIMS/$name"
		if [ -e "$shim" ] && ! grep -qxF "$MARK" "$shim"; then
			echo "$shim exists and is not this bundle's; not replacing it" >&2
			exit 1
		fi
		printf '#!/bin/sh\n%s\nexec "%s/%s" "$@"\n' "$MARK" "$BIN" "$name" >"$shim"
{{if .SystemOwner}}		chown "$OWNER:$GROUP" "$shim"
{{end}}		chmod 755 "$shim"
	done
}{{end}}`
