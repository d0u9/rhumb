package deploy

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"text/template"

	"github.com/d0u9/rhumb/bundle"
)

type launchdManager struct{}

func (launchdManager) name(Service) string { return "launchd" }

// check refuses what a launchd agent cannot carry, in the order Build has
// always checked it.
func (launchdManager) check(svc Service, platform string) error {
	if len(svc.EnvFiles) > 0 {
		return errors.New("env_files is not supported by launchd bundles yet")
	}
	if len(svc.Hooks.Start) > 0 || len(svc.Hooks.Stop) > 0 {
		return fmt.Errorf("hooks are run by systemd; %s has none", platform)
	}
	if len(svc.Capabilities) > 0 {
		return fmt.Errorf("capabilities are Linux's; %s has none to give", platform)
	}
	if svc.Schedule != "" {
		return fmt.Errorf("schedule is run by a systemd timer; %s has none", platform)
	}
	return nil
}
func (launchdManager) relabel() bool { return false }

// defaultDir keeps the bundle where it was unpacked.
func (launchdManager) defaultDir(bundle.Manifest, string) string { return `"$HERE"` }
func (launchdManager) ctl(h hostCtl) ([]byte, error) {
	h["ChecksumTool"] = "shasum -a 256"
	return executeHost(launchdCtl, h)
}

var launchdCtl = template.Must(template.Must(template.New("ctl").Parse(hostShell)).Parse(ctlDarwin))

const ctlDarwin = `#!/bin/sh
# ctl for {{.M.Node}}/{{.M.Instance}} ({{.M.Service}}), written by {{.Writer}}.
#
#   ./ctl install      put the program in place; nothing starts
#   ./ctl start | stop     run under launchd until stopped or logged out
#   ./ctl enable | disable start at every login, or no longer
#   ./ctl uninstall    stop, disable, unlink; --purge also deletes var/
#   ./ctl reload | status | logs
#   ./ctl link | unlink    put the bundle's commands on $PATH, or take them off
#   ./ctl run          run in the foreground, for debugging
#
# The bundle may be unpacked anywhere. With a dir in its manifest, install
# copies it there and keeps var/; without, it stays where it is.
set -eu

HERE=$(cd "$(dirname "$0")" && pwd -P)
DIR={{.Dir}}
LABEL={{.Label}}
# Enabled, the plist is in LaunchAgents and launchd loads it at login;
# started only, it is in var/ and nothing loads it again.
AGENT="$HOME/Library/LaunchAgents/$LABEL.plist"
SESSION="$DIR/var/$LABEL.plist"
# The program comes from its {{.Source}} source; BIN is its directory.
BIN={{.BinDir}}
# requires fails install when a program the bundle runs with is missing.
{{template "requires" .}}
{{template "install_binary" .}}
{{template "prepare_binary" .}}{{if .AssetDigest}}
{{template "asset_preflight" .}}{{end}}
OWNER=$(id -un)
GROUP=$(id -gn)
{{template "self_signed" .}}
DOMAIN="gui/$(id -u)"
SHIMS="$HOME/.local/bin"
EXPOSE="{{.Expose}}"
# A shim carries this line, which is how unlink and {{if eq .Tool "rhumb"}}rhumb deploy gc{{else}}gc{{end}} know it
# is this bundle's.
MARK="# {{.Tool}}-bundle: $DIR"

# notice tells what only the running program knows; it never fails ctl.
{{template "notice" .}}
{{template "command_line" .}}

xml() { sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g'; }

copy_in() {
	[ "$HERE" != "$DIR" ] || return 0
	mkdir -p "$DIR"
	rm -rf "$DIR/conf"
	{{if .AssetDigest}}for f in ctl manifest.yaml; do
		cp -R "$HERE/$f" "$DIR/$f"
	done
	cp -R "$ASSET_STAGE/conf" "$DIR/conf"{{else}}for f in ctl manifest.yaml conf; do
		[ ! -e "$HERE/$f" ] || cp -R "$HERE/$f" "$DIR/$f"
	done{{end}}
	copy_bin
	echo "installed into $DIR; $HERE may be deleted"
}

enabled() { [ -f "$AGENT" ]; }

# plist is the file launchd loads this program from.
plist() { if enabled; then echo "$AGENT"; else echo "$SESSION"; fi; }

write_plist() {
	PLIST=$1
	mkdir -p "$DIR/var/log" "$(dirname "$PLIST")"
	{
		cat <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key><string>$LABEL</string>
	<key>{{.BundleKey}}</key><string>$(printf %s "$DIR" | xml)</string>
	<key>ProgramArguments</key>
	<array>
EOF
		command_line | while IFS= read -r a; do
			printf '\t\t<string>%s</string>\n' "$(printf %s "$a" | xml)"
		done
		cat <<EOF
	</array>
	<key>WorkingDirectory</key><string>$(printf %s "$DIR/var" | xml)</string>
	<key>EnvironmentVariables</key>
	<dict>
		<key>PATH</key><string>$(printf %s "$PATH" | xml)</string>
	</dict>
	<key>RunAtLoad</key><true/>
	<key>KeepAlive</key><true/>
	<key>StandardOutPath</key><string>$(printf %s "$DIR/var/log/out.log" | xml)</string>
	<key>StandardErrorPath</key><string>$(printf %s "$DIR/var/log/err.log" | xml)</string>
</dict>
</plist>
EOF
	} >"$PLIST.tmp"
	mv "$PLIST.tmp" "$PLIST"
}

loaded() { launchctl print "$DOMAIN/$LABEL" >/dev/null 2>&1; }

start() {
	[ -f "$DIR/ctl" ] || { echo "not installed; run ./ctl install" >&2; exit 1; }
	loaded && return 0
	write_plist "$(plist)"
	launchctl bootstrap "$DOMAIN" "$(plist)"
}

# bootout returns before the service is gone. Wait for it: a start right after
# would still see it loaded and do nothing, and reload would leave it stopped.
stop() {
	loaded || return 0
	launchctl bootout "$DOMAIN/$LABEL"
	n=0
	while loaded && [ "$n" -lt 100 ]; do sleep 0.1; n=$((n + 1)); done
}

status() {
	if loaded; then
		launchctl print "$DOMAIN/$LABEL" | grep -E "^$(printf '\t')(state|pid|last exit code) =" | sed 's/^[[:space:]]*//'
	elif [ -f "$DIR/ctl" ]; then
		echo "installed, stopped"
	else
		echo "not installed"
	fi
	if enabled; then echo "starts at login"; else echo "does not start at login"; fi
}

{{template "link" .}}

{{template "unlink_shims" .}}

case "${1:-}" in
install)
	requires; {{if .AssetDigest}}asset_preflight; {{end}}prepare_binary; stage_binary; copy_in; publish_binary; self_signed
	echo "installed; ./ctl start runs it now, ./ctl enable at every login"
	[ -z "$EXPOSE" ] || echo "commands are in $BIN; ./ctl link puts them on \$PATH"
	;;
uninstall)
	stop
	rm -f "$AGENT" "$SESSION"
	unlink_shims
	if [ "${2:-}" = --purge ]; then rm -rf "$DIR/var"; fi
	;;
start) start; notice ;;
stop) stop ;;
enable)
	was=$(loaded && echo 1 || true)
	stop
	write_plist "$AGENT"
	rm -f "$SESSION"
	# Enabling does not start what was stopped.
	[ -z "$was" ] || start
	echo "starts at every login; ./ctl start runs it now"
	;;
disable)
	was=$(loaded && echo 1 || true)
	stop
	rm -f "$AGENT"
	[ -z "$was" ] || start
	echo "no longer starts at login"
	;;
reload) if loaded; then stop; start; fi ;;
status) status; if loaded; then notice; fi ;;
logs) tail -n 100 "$DIR"/var/log/*.log ;;
link) link{{/* Only a custom tool renames plist keys: a default build keeps
	the historical ctl byte for byte, and its plists already say RhumbBundle.
	Going back to rhumb is regenerated by enable or start instead. */}}{{if ne .Tool "rhumb"}}
	# Rename the bundle key in existing plists; nothing else in them, such
	# as PATH, changes, and the running service is left alone.
	for p in "$AGENT" "$SESSION"; do
		[ -f "$p" ] || continue
		sed 's|^\(	<key>\)[A-Za-z0-9_-]*Bundle\(</key><string>\)|\1{{.BundleKey}}\2|' "$p" >"$p.tmp"
		mv "$p.tmp" "$p"
	done{{end}} ;;
unlink) unlink_shims ;;
run) mkdir -p "$DIR/var"; cd "$DIR/var"; set -- {{.Args}}; exec "$@" ;;
*) sed -n '2p; 3,/^#$/p' "$0" | sed 's/^# \{0,1\}//' >&2; exit 2 ;;
esac
`

// hostLeftovers is the launchd half of gc: agents under prefix in
// ~/Library/LaunchAgents whose bundle is gone. A manager with leftovers of
// its own adds them here.
func hostLeftovers(home, prefix, tool string) ([]Leftover, error) {
	bundleKey := regexp.MustCompile(`<key>` + regexp.QuoteMeta(toolBundleKey(tool)) + `</key><string>([^<]*)</string>`)
	var out []Leftover
	plists, _ := filepath.Glob(filepath.Join(home, "Library", "LaunchAgents", prefix+".*.plist"))
	for _, p := range plists {
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		m := bundleKey.FindSubmatch(data)
		if m == nil {
			continue
		}
		bundle := unescapeXML(string(m[1]))
		if gone(bundle) {
			out = append(out, Leftover{Kind: "launchd", Path: p, Label: strings.TrimSuffix(filepath.Base(p), ".plist"), Bundle: bundle})
		}
	}
	return out, nil
}

// removeHostLeftover boots out a launchd leftover that is still loaded; it
// leaves deleting the file to Leftover.Remove.
func removeHostLeftover(l Leftover) error {
	if l.Kind == "launchd" {
		domain := "gui/" + strconv.Itoa(os.Getuid()) + "/" + l.Label
		if exec.Command("launchctl", "print", domain).Run() == nil {
			if out, err := exec.Command("launchctl", "bootout", domain).CombinedOutput(); err != nil {
				return errors.New(strings.TrimSpace(string(out)))
			}
		}
	}
	return nil
}

func unescapeXML(s string) string {
	return strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&").Replace(s)
}
