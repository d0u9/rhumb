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

func (hostRuntime) build(m bundle.Manifest, src string, staged *stagedBundle, opt Options, prefix, tool string, releases *releaseResolver) error {
	dst := staged.payload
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
	source, err := hostBinarySource(m, svc, opt, platform)
	if err != nil {
		return err
	}
	if err := checkAssetOutputs(svc.Assets, m); err != nil {
		return err
	}
	label := Label(m, prefix)
	if err := checkReplace(staged.destination, m, label, opt.Relabel && mgr.relabel()); err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "rhumb-host-binary-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	artifact, err := buildHostBinary(svc, source, platform, opt, work, releases)
	if err != nil {
		return err
	}
	ships, err := shipped(m.Service, opt.Services)
	if err != nil {
		return err
	}
	if err := checkHostBinaryFiles(staged.destination, svc, source, artifact, ships); err != nil {
		return err
	}
	if err := stageHostFiles(m, src, dst, ships); err != nil {
		return err
	}
	if artifact != "" {
		if err := copyFile(artifact, filepath.Join(dst, "bin", filepath.Base(artifact)), 0o755); err != nil {
			return err
		}
	}
	assets, err := stageAssets(svc.Assets, dst, releases)
	if err != nil {
		return err
	}
	indexDigest, count, err := writeAssetIndex(dst, assets)
	if err != nil {
		return err
	}
	h := newHostCtl(m, svc, label, source, platform, opt.InstallRoot, tool, mgr)
	h["AssetIndex"], h["AssetDigest"], h["AssetCount"] = assetChecksums, indexDigest, count
	ctl, err := mgr.ctl(h)
	if err != nil {
		return err
	}
	staged.assets = assets
	staged.managed = []string{"bin", "conf", bundle.ManifestFile, "ctl"}
	return os.WriteFile(filepath.Join(dst, "ctl"), ctl, 0o755)
}

// hostBinarySource is the deploy plan shared by Describe and Build.
func hostBinarySource(m bundle.Manifest, svc Service, opt Options, platform string) (string, error) {
	if opt.Binary != "" {
		return SourceRelease, nil
	}
	source := svc.Source()
	mode := downloadFor(m, opt)
	if err := CheckDownload(mode); err != nil {
		return "", err
	}
	if builder := sourceBuilders[source]; builder != nil {
		if mode != DownloadBuild {
			return "", fmt.Errorf("%s source needs --download build or a prebuilt binary", source)
		}
		return source, builder.check(svc.Binary.Sources, platform, opt)
	}
	if source == SourceRelease {
		if _, err := svc.Binary.Release.URLFor(platform); err != nil {
			return "", err
		}
		if mode == DownloadInstall {
			return sourceReleaseOnMachine, nil
		}
	}
	return source, nil
}

func buildHostBinary(svc Service, source, platform string, opt Options, work string, releases *releaseResolver) (string, error) {
	name := filepath.Join(work, svc.Binary.Name)
	switch {
	case opt.Binary != "":
		return name, copyFile(opt.Binary, name, 0o755)
	case source == SourceRelease:
		return name, fetch(svc, platform, name, releases)
	}
	if builder := sourceBuilders[source]; builder != nil {
		binary, err := builder.build(svc.Binary.Sources, platform, opt, work)
		if err != nil {
			return "", err
		}
		return name + ".gz", gzipBinary(binary, name+".gz")
	}
	return "", nil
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

func checkHostBinaryFiles(dst string, svc Service, source, artifact string, ships map[string][]byte) error {
	if strings.HasSuffix(artifact, ".gz") {
		for _, name := range []string{svc.Binary.Name, filepath.Base(artifact)} {
			if _, exists := ships[name]; exists {
				return fmt.Errorf("shipped file %q conflicts with the built executable", name)
			}
		}
	}
	if source == SourcePath {
		bin, err := filepath.Abs(filepath.Join(dst, "bin"))
		if err != nil {
			return err
		}
		if physical := resolvedBinaryPath(bin); physical != "" {
			bin = physical
		}
		for _, name := range []string{svc.Binary.Path, resolvedBinaryPath(svc.Binary.Path)} {
			if name == "" {
				continue
			}
			absolute, err := filepath.Abs(name)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(bin, absolute)
			if err == nil && filepath.IsLocal(rel) {
				if _, err := os.Lstat(name); err == nil {
					return fmt.Errorf("rebuilding here would remove the installed executable %s; build into a separate directory", svc.Binary.Path)
				}
			}
		}
	}
	return nil
}

func resolvedBinaryPath(name string) string {
	resolved, _ := filepath.EvalSymlinks(name)
	return resolved
}

func stageHostFiles(m bundle.Manifest, src, dst string, ships map[string][]byte) error {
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
	if d.Err == nil {
		d.Err = checkAssetOutputs(svc.Assets, m)
	}
	source, err := hostBinarySource(m, svc, opt, d.Platform)
	if err != nil {
		d.Err = err
		return d
	}
	switch {
	case opt.Binary != "":
		d.Binary = "local " + opt.Binary
	case sourceBuilders[source] != nil:
		d.Binary = sourceBuilders[source].describe(svc.Binary.Sources) + " built into the bundle"
	case svc.Binary.Release != nil:
		r := svc.Binary.Release
		d.Binary = svc.Binary.Name + " " + r.Version + " release, downloaded "
		if downloadFor(m, opt) != DownloadBuild {
			d.Binary += "on the machine"
		} else {
			d.Binary += "now"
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
		"BinaryName": shQuote(svc.Binary.Name), "BinaryTarget": binaryTarget(svc, source),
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

// binaryTarget is the executable a host bundle must have before it can run.
func binaryTarget(svc Service, source string) string {
	switch source {
	case SourceApt:
		return "''"
	case SourcePath:
		return shQuote(svc.Binary.Path)
	default:
		return `"$DIR/bin/"` + shQuote(svc.Binary.Name)
	}
}

// installBinary is the body of ctl's install_binary: what puts the program
// on the machine when the bundle does not carry it.
func installBinary(svc Service, source, platform string) string {
	name := shQuote(svc.Binary.Name)
	src := svc.Binary
	switch source {
	case SourceApt:
		return fmt.Sprintf(`if ! command -v %s >/dev/null 2>&1; then
		apt-get update
		apt-get install -y %s
	fi
	program=$(command -v %s) || program=
	if [ ! -f "$program" ] || [ ! -x "$program" ]; then
		printf 'Package did not provide executable %%s. Install it on PATH and run ./ctl install again.\n' %s >&2
		exit 1
	fi
	BIN=$(dirname "$program")`, name, shQuote(src.Apt), name, name)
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
	unpack := `tar -xf "$tmp/archive" -C "$tmp" ` + member + ` || exit 1
	mv "$tmp/"` + member + ` "$tmp/"` + name
	if rel.Member == "" {
		unpack = `tar -xf "$tmp/archive" -C "$tmp" ` + name
	}
	if !rel.Archive() {
		unpack = `mv "$tmp/archive" "$tmp/"` + name
	}
	return strings.Join([]string{

		`command -v curl >/dev/null 2>&1 || { echo "downloading the release needs curl" >&2; exit 1; }`,
		`VERSION=` + version,
		`[ -n "$VERSION" ] || { echo "could not look up the latest release" >&2; exit 1; }`,
		`tmp=$BINARY_TMP`,
		`curl -fsSL ` + url + ` -o "$tmp/archive"`,
		unpack,
		`chmod 755 "$tmp/"` + name,
		`PAYLOAD="$tmp/"` + name,
	}, "\n\t")
}

const hostShell = assetShell + `{{define "requires"}}requires() {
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
{{define "prepare_binary"}}prepare_binary() {
	TARGET={{.BinaryTarget}}
	NAME={{.BinaryName}}
	PAYLOAD=
	BINARY_TMP=
	PUBLISH_TMP=
	KEEP=
	RETAIN_TARGET=
	trap 'if [ -n "$BINARY_TMP" ]; then rm -rf "$BINARY_TMP"; fi; if [ -n "$PUBLISH_TMP" ]; then rm -f "$PUBLISH_TMP"; fi{{if .AssetDigest}}; rm -rf "$ASSET_STAGE"{{end}}' EXIT
	if [ -z "$TARGET" ]; then install_binary; return; fi
	case "$TARGET" in
		"$DIR/bin/"*) KEEP=${TARGET#"$DIR/bin/"}; KEEP=${KEEP%%/*};;
	esac
	if [ "$TARGET" = "$DIR/bin/$NAME" ] && [ "$HERE" != "$DIR" ] && [ -e "$HERE/bin/$NAME" ]; then
		PAYLOAD="$HERE/bin/$NAME"
	elif [ "$TARGET" = "$DIR/bin/$NAME" ] && [ -f "$HERE/bin/$NAME.gz" ]; then
		command -v gzip >/dev/null 2>&1 || { echo "unpacking $NAME needs gzip" >&2; exit 1; }
		BINARY_TMP=$(mktemp -d)
		gzip -dc "$HERE/bin/$NAME.gz" > "$BINARY_TMP/$NAME"
		chmod 755 "$BINARY_TMP/$NAME"
		PAYLOAD="$BINARY_TMP/$NAME"
	elif [ -f "$TARGET" ] && [ -s "$TARGET" ] && [ -x "$TARGET" ]; then
		RETAIN_TARGET=$TARGET
		return
{{if eq .Source "install-time release"}}	else
		BINARY_TMP=$(mktemp -d)
		install_binary
{{end}}	fi
	if [ -d "$TARGET" ]; then
		printf 'Executable path is a directory: %s\n' "$TARGET" >&2
		exit 1
	fi
	[ -n "$PAYLOAD" ] && [ -f "$PAYLOAD" ] && [ -s "$PAYLOAD" ] && [ -x "$PAYLOAD" ] && return
	printf 'Missing executable. Put it at %s and run ./ctl install again.\n' "$TARGET" >&2
	exit 1
}
protected_bin_entry() {
	[ "$1" = "$KEEP" ] && return 0
	[ -n "$RETAIN_TARGET" ] || return 1
	link=$RETAIN_TARGET
	bin_root=$(cd "$DIR/bin" && pwd -P)
	remaining=40
	while [ "$remaining" -gt 0 ]; do
		case "$link" in
			"$DIR/bin/$1"|"$DIR/bin/$1/"*) return 0;;
		esac
		parent=$(cd "$(dirname "$link")" && pwd -P) || return 1
		link="$parent/${link##*/}"
		case "$link" in
			"$bin_root/$1"|"$bin_root/$1/"*) return 0;;
		esac
		[ -L "$link" ] || return 1
		next=$(readlink "$link") || return 1
		case "$next" in /*) link=$next;; *) link="$parent/$next";; esac
		remaining=$((remaining - 1))
	done
	return 1
}
copy_bin() {
	mkdir -p "$DIR/bin"
	for entry in "$DIR/bin/"* "$DIR/bin/".[!.]* "$DIR/bin/"..?*; do
		[ -e "$entry" ] || [ -L "$entry" ] || continue
		[ "$entry" = "$PUBLISH_TMP" ] || protected_bin_entry "${entry##*/}" || rm -rf "$entry"
	done
	for entry in "$HERE/bin/"* "$HERE/bin/".[!.]* "$HERE/bin/"..?*; do
		[ -e "$entry" ] || [ -L "$entry" ] || continue
		file=${entry##*/}
		if protected_bin_entry "$file"; then continue; fi
		[ "$file" != "$NAME.gz" ] || [ "$TARGET" != "$DIR/bin/$NAME" ] || continue
{{if .SystemOwner}}		cp -a "$entry" "$DIR/bin/$file"
		chown -R "$OWNER:$GROUP" "$DIR/bin/$file"
{{else}}		cp -R "$entry" "$DIR/bin/$file"
{{end}}	done
}
stage_binary() {
	[ -n "$PAYLOAD" ] || return 0
	mkdir -p "$DIR/bin"
	PUBLISH_TMP=$(mktemp "$DIR/bin/.binary.XXXXXXXX")
	install -m 755{{if .SystemOwner}} -o "$OWNER" -g "$GROUP"{{end}} "$PAYLOAD" "$PUBLISH_TMP"
}
publish_binary() {
	[ -n "$PUBLISH_TMP" ] || return 0
	mv -f "$PUBLISH_TMP" "$TARGET"
	PUBLISH_TMP=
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
