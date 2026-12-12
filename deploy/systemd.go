package deploy

import (
	"errors"
	"path"
	"strings"
	"text/template"
	"unicode"

	"github.com/d0u9/rhumb/bundle"
)

// DefaultInstallRoot is where a Linux host bundle is installed when its
// manifest names no dir and Options.InstallRoot is empty:
// <root>/<service>, beside /srv/docker.
const DefaultInstallRoot = "/srv/rhumb"

type systemdManager struct{}

func (systemdManager) name(svc Service) string {
	if svc.Schedule != "" {
		return "systemd timer (" + svc.Schedule + ")"
	}
	return "systemd"
}
func (systemdManager) check(svc Service, platform string) error {
	if svc.Schedule == "" {
		return nil
	}
	if len(svc.Hooks.Start) > 0 || len(svc.Hooks.Stop) > 0 {
		return errors.New("hooks and schedule cannot be combined: ExecStartPre and ExecStopPost run on every oneshot invocation, rather than once before start and after stop")
	}
	if strings.ContainsFunc(svc.Schedule, unicode.IsControl) {
		return errors.New("schedule contains a control character")
	}
	return nil
}
func (systemdManager) relabel() bool { return true }

// defaultDir is <root>/<service>, root being DefaultInstallRoot when empty.
func (systemdManager) defaultDir(m bundle.Manifest, root string) string {
	if root == "" {
		root = DefaultInstallRoot
	}
	return shQuote(path.Join(root, m.Service))
}
func (systemdManager) ctl(h hostCtl) ([]byte, error) {
	h["SystemOwner"] = true
	h["ChecksumTool"] = "sha256sum"
	return executeHost(systemdCtl, h)
}

var systemdCtl = template.Must(template.Must(template.New("ctl").Parse(hostShell)).Parse(ctlLinux))

const ctlLinux = `{{define "unit_header"}}		echo "# Written by $DIR/ctl. Do not edit: rebuild the bundle."
		echo "[Unit]"
		echo "Description={{.M.Service}} {{.M.Node}}/{{.M.Instance}}"{{end}}#!/bin/sh
# ctl for {{.M.Node}}/{{.M.Instance}} ({{.M.Service}}), written by {{.Writer}}.
#
{{if .Schedule}}#   ./ctl install      install units and enable the timer
#   ./ctl uninstall    stop timer and service, unregister, unlink
#                      --purge also deletes var/
#   ./ctl start | stop     resume or pause the schedule
#   ./ctl reload | status | logs
#   ./ctl trigger      run once through the service manager
#   ./ctl link | unlink    put commands on the owner's $PATH
#   ./ctl run          run once in the foreground, for debugging
#
{{else}}#   ./ctl install      copy into the install dir, register with systemd,
#                      link commands, start
#   ./ctl uninstall    stop, unregister, unlink; --purge also deletes var/
#   ./ctl start | stop | reload | status | logs
#   ./ctl link | unlink    put the bundle's commands on the owner's $PATH
#   ./ctl run          run in the foreground, for debugging
#
{{end}}# The bundle may be unpacked anywhere. install copies ctl, bin/, conf/ and
# manifest.yaml into DIR, replacing what was there and keeping DIR/var, the
# program's state; the unpacked bundle may then be deleted. The program runs
# as the owner of the unpacked bundle, with DIR/var as its working directory.
set -eu

HERE=$(cd "$(dirname "$0")" && pwd -P)
DIR={{.Dir}}
LABEL={{.Label}}
UNIT="/etc/systemd/system/$LABEL.service"
{{- if .Schedule}}
TIMER="/etc/systemd/system/$LABEL.timer"
SCHEDULE={{.Schedule}}
{{- end}}
# The program comes from its {{.Source}} source; BIN is its directory.
BIN={{.BinDir}}
# requires fails install when a program the bundle runs with is missing.
{{template "requires" .}}
# notice tells what only the running program knows; it never fails ctl.
{{template "notice" .}}
{{template "install_binary" .}}
{{template "prepare_binary" .}}{{if .AssetDigest}}
{{template "asset_preflight" .}}{{end}}
{{template "self_signed" .}}
OWNER=$(stat -c %U "$HERE")
GROUP=$(stat -c %G "$HERE")
SHIMS="$(getent passwd "$OWNER" | cut -d: -f6)/.local/bin"
EXPOSE="{{.Expose}}"
# A shim carries this line, which is how unlink knows it is this bundle's.
MARK="# {{.Tool}}-bundle: $DIR"

{{template "command_line" .}}
# hook KEY ARGS... writes a unit line that runs ARGS as root, unless its
# program is missing or empty.
hook() {
	key=$1; shift
	[ $# -gt 0 ] && [ -s "$1" ] || return 0
	printf '%s=+' "$key"
	for a; do printf '%s ' "$(unit_word "$a")"; done
	echo
}
# run_stop_hook runs the stop hook now, as uninstall does after stopping.
run_stop_hook() { set -- {{.HookStop}}; if [ $# -gt 0 ] && [ -s "$1" ]; then "$@" || true; fi; }
env_files() { set -- {{.EnvFiles}}; for a; do printf '%s\n' "$a"; done; }

# systemd takes a path setting as the rest of the line, unquoted, and expands
# % in it.
unit_path() { printf %s "$1" | sed -e 's/%/%%/g'; }

# In a command line, systemd reads a quoted word with C-style escapes and
# expands %.
unit_word() { printf '"%s"' "$(printf %s "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g' -e 's/%/%%/g')"; }

as_root() { [ "$(id -u)" = 0 ] || exec sudo "$0" "$@"; }

# copy_in replaces DIR's copy of the bundle with this one, leaving var/.
copy_in() {
	[ "$HERE" != "$DIR" ] || return 0
	install -d -o "$OWNER" -g "$GROUP" -m 755 "$DIR"
	rm -rf "$DIR/conf"
	{{if .AssetDigest}}for f in ctl manifest.yaml; do
		cp -a "$HERE/$f" "$DIR/$f"
	done
	cp -a "$ASSET_STAGE/conf" "$DIR/conf"{{else}}for f in ctl manifest.yaml conf; do
		[ ! -e "$HERE/$f" ] || cp -a "$HERE/$f" "$DIR/$f"
	done{{end}}
	copy_bin
	chown -R "$OWNER:$GROUP" "$DIR/ctl" "$DIR/manifest.yaml" "$DIR/conf"
	echo "installed into $DIR; $HERE may be deleted"
}

{{if .Schedule}}validate_schedule() {
	systemd-analyze calendar -- "$SCHEDULE" >/dev/null
}

write_timer() {
	{
{{template "unit_header" .}}
		echo
		echo "[Timer]"
		printf 'OnCalendar=%s\n' "$SCHEDULE"
		echo "Persistent=true"
		echo "Unit=$LABEL.service"
		echo
		echo "[Install]"
		echo "WantedBy=timers.target"
	} >"$TIMER.tmp"
	mv "$TIMER.tmp" "$TIMER"
}

{{end}}write_unit() {
	install -d -o "$OWNER" -g "$GROUP" -m 700 "$DIR/var"
	{
{{template "unit_header" .}}
		echo "Wants=network-online.target"
		echo "After=network-online.target"
		echo
		echo "[Service]"
{{- if .Schedule}}
		echo "Type=oneshot"
{{- end}}
		echo "User=$OWNER"
		echo "Group=$GROUP"
		echo "WorkingDirectory=$(unit_path "$DIR/var")"
		env_files | while IFS= read -r f; do echo "EnvironmentFile=$(unit_path "$f")"; done
		printf 'ExecStart='
		command_line | while IFS= read -r a; do printf '%s ' "$(unit_word "$a")"; done
		echo
		hook ExecStartPre {{.HookStart}}
		hook ExecStopPost {{.HookStop}}
{{if not .Schedule}}		echo "Restart=always"
		echo "RestartSec=5"
{{end}}		echo "NoNewPrivileges=true"
		# The program gets these capabilities and no other; none is written
		# as an empty bounding set, which keeps none.
		echo "AmbientCapabilities={{.Capabilities}}"
		echo "CapabilityBoundingSet={{.Capabilities}}"
		# State a program keeps under XDG directories, such as a web
		# server's certificates, stays in var/ with the rest of it.
		echo "Environment=$(unit_word "XDG_DATA_HOME=$DIR/var/share") $(unit_word "XDG_CONFIG_HOME=$DIR/var/config") $(unit_word "XDG_STATE_HOME=$DIR/var/state") $(unit_word "XDG_CACHE_HOME=$DIR/var/cache")"
{{if not .Schedule}}		echo
		echo "[Install]"
		echo "WantedBy=multi-user.target"
{{end}}	} >"$UNIT.tmp"
	mv "$UNIT.tmp" "$UNIT"
{{- if .Schedule}}
	write_timer
{{- end}}
	systemctl daemon-reload
}

{{template "link" .}}

{{template "unlink_shims" .}}

case "${1:-}" in
{{if .Schedule}}install)
	requires; as_root "$@"
	validate_schedule
	{{if .AssetDigest}}asset_preflight; {{end}}prepare_binary; stage_binary; copy_in; publish_binary; self_signed
	# A resident service of the same label is replaced: stop it and drop its
	# boot link before the oneshot unit takes its name.
	if [ -e "/etc/systemd/system/multi-user.target.wants/$LABEL.service" ]; then
		systemctl disable --now "$LABEL.service"
	fi
	write_unit
	systemctl enable "$LABEL.timer"; systemctl restart "$LABEL.timer"
	systemctl --no-pager list-timers "$LABEL.timer"
	notice
	;;
uninstall)
	as_root "$@"
	if [ -f "$TIMER" ]; then systemctl disable --now "$LABEL.timer"; fi
	if [ -f "$UNIT" ]; then systemctl stop "$LABEL.service"; fi
	rm -f "$UNIT" "$TIMER"
	systemctl daemon-reload
	unlink_shims
	if [ "${2:-}" = --purge ]; then rm -rf "$DIR/var"; fi
	;;
start) as_root "$@"; systemctl start "$LABEL.timer"; notice ;;
stop) as_root "$@"; systemctl stop "$LABEL.timer"; systemctl stop "$LABEL.service" ;;
reload) as_root "$@"; validate_schedule; write_unit; systemctl restart "$LABEL.timer" ;;
status) systemctl --no-pager status "$LABEL.timer" "$LABEL.service" || true; notice ;;
trigger) as_root "$@"; systemctl start "$LABEL.service" ;;
{{else}}install) requires; as_root "$@"; {{if .AssetDigest}}asset_preflight; {{end}}prepare_binary; stage_binary; copy_in; publish_binary; self_signed; write_unit; systemctl enable "$LABEL"; systemctl restart "$LABEL"; systemctl --no-pager status "$LABEL" | head -n 3; notice ;;
uninstall)
	as_root "$@"
	if [ -f "$UNIT" ]; then systemctl disable --now "$LABEL"; fi
	# Stopping ran it already; again, for a unit that was not running.
	run_stop_hook
	rm -f "$UNIT"
	systemctl daemon-reload
	unlink_shims
	if [ "${2:-}" = --purge ]; then rm -rf "$DIR/var"; fi
	;;
start) as_root "$@"; systemctl start "$LABEL"; notice ;;
stop) as_root "$@"; systemctl stop "$LABEL" ;;
reload) as_root "$@"; write_unit; systemctl restart "$LABEL" ;;
status) systemctl --no-pager status "$LABEL" || true; notice ;;
{{end}}logs) shift; journalctl --no-pager -u "$LABEL" -n 100 "$@" ;;
link) as_root "$@"; link ;;
unlink) as_root "$@"; unlink_shims ;;
run)
	mkdir -p "$DIR/var"; cd "$DIR/var"
	set -a
	IFS='
'
	for f in $(env_files); do . "$f"; done
	unset IFS
	set +a
	set -- {{.Args}}; exec "$@"
	;;
*) sed -n '2p; 3,/^#$/p' "$0" | sed 's/^# \{0,1\}//' >&2; exit 2 ;;
esac
`
