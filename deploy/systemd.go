package deploy

import (
	"errors"
	"path"
	"path/filepath"
	"strings"
	"text/template"
	"unicode"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/hostprogram"
	"github.com/d0u9/rhumb/internal/platform"
	"github.com/d0u9/rhumb/internal/runmode"
)

// DefaultInstallRoot is where a Linux host bundle is installed when its
// manifest names no dir and Options.InstallRoot is empty:
// <root>/<service>, beside /srv/docker.
const DefaultInstallRoot = "/srv/rhumb"

const unitRoot = "/etc/systemd/system"

// selinuxFS is where a kernel with SELinux shows its state.
const selinuxFS = "/sys/fs/selinux"

type systemdManager struct{}

func (systemdManager) name(svc hostprogram.Service) string {
	if svc.Schedule != "" {
		return platform.Systemd + " timer (" + svc.Schedule + ")"
	}
	return platform.Systemd
}

// systemdRun is there while systemd runs the machine: sd_booted(3).
const systemdRun = "/run/systemd/system"

func (systemdManager) present() string { return "[ -d " + systemdRun + " ]" }

// linuxMachines is what uname -m prints on a machine that runs programs of a
// GOARCH, where that is not the GOARCH itself. It does not say whether a 64-bit
// kernel also runs 32-bit programs, nor the byte order of a MIPS.
var linuxMachines = map[string]machineCheck{
	"386":      {Runs: "i?86", Maybe: "x86_64"},
	"amd64":    {Runs: "x86_64"},
	"arm":      {Runs: "arm*", Maybe: "aarch64"},
	"arm64":    {Runs: "aarch64"},
	"loong64":  {Runs: "loongarch64"},
	"mips":     {Maybe: "mips*"},
	"mipsle":   {Maybe: "mips*"},
	"mips64":   {Maybe: "mips64*"},
	"mips64le": {Maybe: "mips64*"},
}

func (systemdManager) machine(arch string) machineCheck {
	check, ok := linuxMachines[arch]
	if !ok {
		check.Runs = arch
	}
	check.Command = "uname -m"
	return check
}

func (systemdManager) searched(s Scan) string { return filepath.Join(s.root(), unitRoot) }

// leftovers finds units under the prefix whose bundle is gone, by the mark a
// shim carries too. They belong to root, as the record beside one does, so gc
// only says how to remove them.
func (m systemdManager) leftovers(s Scan) ([]Leftover, error) {
	var out []Leftover
	var problems []error
	for _, kind := range []string{".timer", ".service"} {
		units, _ := filepath.Glob(filepath.Join(m.searched(s), s.LabelPrefix+".*"+kind))
		for _, unit := range units {
			dir, err := markedBundle(unit, s.mark())
			problems = append(problems, err)
			if dir == "" || !gone(dir) {
				continue
			}
			l := Leftover{Kind: platform.Systemd, Path: unit, Label: strings.TrimSuffix(filepath.Base(unit), kind), Bundle: dir}
			l.ByHand = removeUnit(l)
			out = append(out, l)
		}
	}
	return out, errors.Join(problems...)
}

// removeUnit is what the bundle's own uninstall would have done to the unit:
// refuse one changed since ctl wrote it, stop it, and put back what it had
// replaced, enabled and started as that was. It repeats what protectedShell and
// unit_state do, because someone reads and pastes it; AGENTS.md lists the copy,
// and TestRemoveUnit_ReadsWhatCtlRecorded holds the two together.
func removeUnit(l Leftover) string {
	return `(
  set -eu
  cd ` + shQuote(filepath.Dir(l.Path)) + `
  unit=` + shQuote(filepath.Base(l.Path)) + `
  record=` + shQuote(filepath.Base(recordPath(l.Path))) + `
  state() { if [ -e "$1" ]; then echo "$(stat -c %u:%g:%a "$1") $(sha256sum <"$1")"; else echo absent; fi; }
  if [ "$(cat "$record/owner")" != ` + shQuote(l.Label+":"+l.Bundle) + ` ] ||
    [ "$(state "$unit")" != "$(cat "$record/installed")" ] || [ "$(state "$record/original")" != "$(cat "$record/baseline")" ]; then
    echo "$unit or its record changed since it was installed; resolve it by hand" >&2
    exit 1
  fi
  before=$(cat "$record/` + platform.Systemd + `")
  if [ "$(systemctl is-enabled "$unit")" = static ]; then systemctl stop "$unit"; else systemctl disable --now "$unit"; fi
  if [ -e "$record/original" ]; then mv "$record/original" "$unit"; else rm "$unit"; fi
  systemctl daemon-reload
  if [ -e "$unit" ]; then
    case $before in enabled*) systemctl enable "$unit" ;; esac
    case $before in *" active") systemctl start "$unit" ;; esac
  fi
  rm -r "$record"
)`
}

func (systemdManager) unregister(Leftover) error { return nil }

func (systemdManager) check(m bundle.Manifest, svc hostprogram.Service, platform string) error {
	if err := checkSystemdLimits(m.Limits); err != nil {
		return err
	}
	if m.Start == runmode.StartLogin {
		return errors.New("start: login is not supported by systemd bundles: the unit belongs to the machine, not to a user; write boot or manual")
	}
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

func (systemdManager) systemPath() string {
	return "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
}

// systemdRestart is Restart= for each runmode restart.
var systemdRestart = map[string]string{
	runmode.RestartAlways: "always", runmode.RestartOnFailure: "on-failure", runmode.RestartNever: "no",
}

// defaultDir is <root>/<service>, root being DefaultInstallRoot when empty.
func (systemdManager) defaultDir(m bundle.Manifest, root string) string {
	if root == "" {
		root = DefaultInstallRoot
	}
	return shQuote(path.Join(root, m.Service))
}
func (systemdManager) ctl(h hostCtl) ([]byte, error) {
	h["SystemOwner"] = true
	h["FileMeta"] = "stat -c '%u:%g:%a'"
	h["UnitRoot"] = unitRoot
	// The state of a replaced unit, kept in the record beside it.
	h["ManagerState"] = platform.Systemd
	h["SELinuxFS"] = selinuxFS
	h["RestartSetting"] = systemdRestart[h["Restart"].(string)]
	addSystemdLimits(h, h["M"].(bundle.Manifest).Limits)
	return executeHost(systemdCtl, h)
}

var systemdCtl = template.Must(template.Must(template.New("ctl").Parse(hostShell + systemdLimitShell)).Parse(ctlLinux))

const ctlLinux = `{{define "unit_header"}}		echo "# Written by $DIR/ctl. Do not edit: rebuild the bundle."
		echo "$MARK"
		echo "[Unit]"
		echo "Description={{.M.Service}} {{.M.Node}}/{{.M.Instance}}"{{end}}#!/bin/sh
# ctl for {{.M.Node}}/{{.M.Instance}} ({{.M.Service}}), written by {{.Writer}}.
#
{{if .Schedule}}#   ./ctl install      install units and start the schedule{{if .Manual}} once ./ctl start says so{{end}}
#   ./ctl uninstall    stop timer and service, unregister, unlink
#                      --purge also deletes {{.RuntimeDir}}/var/
#   ./ctl start | stop     resume the schedule, or pause it until start
#   ./ctl restart | status | logs [-f] [-n lines]
#   ./ctl trigger      run once through the service manager
#   ./ctl link | unlink    put commands on the owner's $PATH
#   ./ctl run          run once in the foreground, for debugging
{{if .BinModule}}#   ./ctl bin          show, download or roll back the program
{{end}}#   --yes, or -y, after a command approves what it would ask about, for scripts
#
{{else}}#   ./ctl install      copy into the install dir, register with systemd,
#                      link commands{{if .Manual}}; ./ctl start runs it{{else}}, start, now and at every boot{{end}}
#   ./ctl uninstall    stop, unregister, unlink; --purge also deletes {{.RuntimeDir}}/var/
#   ./ctl start | stop     run it, or keep it stopped until start
#   ./ctl restart | status | logs [-f] [-n lines]
#   ./ctl link | unlink    put the bundle's commands on the owner's $PATH
#   ./ctl run          run in the foreground, for debugging
{{if .BinModule}}#   ./ctl bin          show, download or roll back the program
{{end}}#   --yes, or -y, after a command approves what it would ask about, for scripts
#
{{end}}# The bundle may be unpacked anywhere. install copies managed files
# into DIR, preserving other files, including DIR/{{.RuntimeDir}}/var, the
# program's state; the unpacked bundle may then be deleted. The program runs
# as the owner of the unpacked bundle, with DIR/{{.RuntimeDir}}/var as its working directory.
set -eu

{{template "options" .}}
{{template "check_manager" .}}HERE=$(cd "$(dirname "$0")" && pwd -P)
DIR={{.Dir}}
# DIR is written as it is declared, everywhere and in every record, also where a
# link leads to it.
if [ "$HERE" -ef "$DIR" ]; then HERE=$DIR; fi
ROOT="$DIR/{{.RuntimeDir}}"
INPUT="$HERE/{{.RuntimeDir}}"
{{.Storage}}
LABEL={{.Label}}
UNIT="{{.UnitRoot}}/$LABEL.service"
SERVICE_LINK="${UNIT%/*}/multi-user.target.wants/$LABEL.service"
{{- if .Schedule}}
TIMER="{{.UnitRoot}}/$LABEL.timer"
TIMER_LINK="${TIMER%/*}/timers.target.wants/$LABEL.timer"
SCHEDULE={{.Schedule}}
{{- end}}
# STARTS is the unit that boot and ctl start and stop.
STARTS="$LABEL.{{if .Schedule}}timer{{else}}service{{end}}"
# The program comes from its {{.Source}} source; BIN is its directory.
BIN={{.BinDir}}
# requires fails install when a program the bundle runs with is missing.
{{template "requires" .}}
# notice tells what only the running program knows; it never fails ctl.
{{template "notice" .}}
{{template "install_binary" .}}
{{template "prepare_binary" .}}{{if .AssetDigest}}
{{template "host_asset_preflight" .}}{{end}}
{{template "self_signed" .}}
OWNER=${SUDO_USER:-$(stat -c %U "$HERE")}
if [ -n "${SUDO_USER:-}" ]; then GROUP=$(id -gn "$OWNER"); else GROUP=$(stat -c %G "$HERE"); fi
# An installed service keeps its user, whoever runs ctl.
if [ -d "$ROOT/var" ] && [ ! -L "$ROOT/var" ]; then
	current=$(stat -c %U "$ROOT/var")
	if [ "$current" = UNKNOWN ]; then
		echo "$ROOT/var belongs to a user this machine does not have. Create that user, or give the directory to the service user." >&2
		exit 1
	fi
	if [ "$current" != root ]; then OWNER=$current; GROUP=$(stat -c %G "$ROOT/var"); fi
fi
SHIMS="$(getent passwd "$OWNER" | cut -d: -f6)/.local/bin"
EXPOSE="{{.Expose}}"
# A shim and a unit carry this line, which is how unlink and gc know they are
# this bundle's.
MARK="# {{.Tool}}-bundle: $DIR"

{{template "command_line" .}}
{{template "environment" .}}

# systemd takes a path setting as the rest of the line, unquoted, and expands
# % in it.
unit_path() { printf %s "$1" | sed -e 's/%/%%/g'; }

# systemd reads a quoted word with C-style escapes and expands %.
unit_word() { printf '"%s"' "$(printf %s "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g' -e 's/%/%%/g')"; }
# exec_line writes a command. In its arguments, but not in the path of the
# program, systemd also expands $.
exec_line() {
	unit_word "$1"; shift
	for a; do printf ' %s' "$(unit_word "$(printf %s "$a" | sed -e 's/[$]/$$/g')")"; done
}

as_root() {
	[ "$(id -u)" = 0 ] || { echo "Run a trusted root-owned bundle explicitly with sudo." >&2; exit 1; }
	[ "$(id -u "$OWNER")" != 0 ] || fail_file "a non-root service owner is required"
	check_parent "$ROOT/var/data"
	for target in "$HERE/ctl" "$HERE" "$DIR" "$DIR/ctl" "$DIR/{{.Managed}}" "$ROOT" "$ROOT/bin"; do
		[ -e "$target" ] || continue
		unsafe=$(find "$target" -maxdepth 0 \( ! -user root -o -perm /022 \) -print) || fail_file "$target"
		[ -z "$unsafe" ] || fail_file "$target"
	done
}
# check_label stops before any change when SELinux would keep systemd from
# starting the program in mnt/bin. It asks the loaded policy which label that
# place gets, and what systemd does with a file of that label. The rule is the
# administrator's to add: it is this machine's policy, not the instance's.
check_label() {
	[ "$BIN" = "$ROOT/bin" ] || return 0
	[ "$(cat {{.SELinuxFS}}/enforce 2>/dev/null)" = 1 ] || return 0
	for tool in matchpathcon selinuxexeccon chcon; do
		command -v "$tool" >/dev/null 2>&1 || { echo "SELinux is enforcing, but $tool is missing: cannot check whether systemd may start the program." >&2; return 0; }
	done
	label=$(matchpathcon -n "$ROOT/bin/program") || { echo "Cannot read the SELinux label of $ROOT/bin." >&2; exit 1; }
	manager=$(tr -d '\000' </proc/1/attr/current)
	probe=$(mktemp)
	if chcon "$label" "$probe" && started=$(selinuxexeccon "$probe" "$manager"); then rm -f "$probe"; else
		rm -f "$probe"
		echo "Cannot ask SELinux whether systemd may start a program labelled $label." >&2
		exit 1
	fi
	# A program that stays in systemd's own domain is one it may not start.
	[ "$started" = "$manager" ] || return 0
	scope=$(printf '%s' "{{if .M.Dir}}$DIR{{else}}${DIR%/*}{{end}}" | sed 's/[].[*^$+?(){}|\\]/\\&/g'){{if not .M.Dir}}'/[^/]+'{{end}}
	cat >&2 <<EOF
SELinux would keep systemd from starting programs in $ROOT/bin (label $label).
Nothing was changed. Add this rule once on this machine, then install again:

  sudo semanage fcontext -a -t bin_t '$scope/{{.RuntimeDir}}/bin(/.*)?'

semanage is in the package policycoreutils-python-utils.
EOF
	exit 1
}
# label_programs gives mnt/bin the labels the machine's policy names for it.
label_programs() {
	[ -e {{.SELinuxFS}}/enforce ] && command -v restorecon >/dev/null 2>&1 || return 0
	restorecon -R "$ROOT/bin"
}
# registered_path is the PATH the installed service has, as unit_word wrote it.
registered_path() {
	[ ! -f "$UNIT" ] || sed -n 's/^Environment="PATH=\(.*\)"$/\1/p' "$UNIT" | sed -e 's/%%/%/g' -e 's/\\\(.\)/\1/g'
}
# registered says whether systemd has a unit of the instance labelled LABEL.
registered() { [ -e "{{.UnitRoot}}/$1.service" ] || [ -e "{{.UnitRoot}}/$1.timer" ]; }
# run_state reads the state of the program itself, a scheduled one's last run.
run_state() (
	load= active= sub= pid= how= code=
	state=$(systemctl show --property=LoadState,ActiveState,SubState,MainPID,ExecMainCode,ExecMainStatus "$LABEL.service") || exit 1
	while IFS='=' read -r key value; do
		case "$key" in
			LoadState) load=$value ;;
			ActiveState) active=$value ;;
			SubState) sub=$value ;;
			MainPID) pid=$value ;;
			ExecMainCode) how=$value ;;
			ExecMainStatus) code=$value ;;
		esac
	done <<EOF
$state
EOF
	case "$load:$active:$sub" in
		not-found:*) echo absent ;;
		*:activating:auto-restart*) echo restarting ;;
		*:active:*|*:activating:*|*:reloading:*|*:deactivating:*) echo "running $pid" ;;
		*:failed:*)
			# 1 is an exit. Otherwise the status is the signal that ended it, which
			# a shell counts from 128.
			case "$how:${code:-0}" in *:0) code=1 ;; 1:*|:*) ;; *) code=$((128 + code)) ;; esac
			echo "ended $code"
			;;
		*) echo 'ended 0' ;;
	esac
)
run_when() {
{{- if .Manual}}
	echo 'starts only by ./ctl start'
{{- else}}
	if systemctl is-enabled --quiet "$STARTS"; then echo 'starts at boot'; else echo 'does not start at boot until ./ctl start'; fi
{{- end}}
}
show_logs() { journalctl --no-pager -u "$LABEL" -n "$LINES" ${FOLLOW:+-f}; }
{{template "run" .}}
# begin start|restart runs what ctl starts, and has boot start it too unless it
# is started by hand.
begin() {
{{- if not .Manual}}
	systemctl enable "$STARTS"
{{- end}}
	systemctl "$1" "$STARTS"
{{- if not .Schedule}}
	watch_start
{{- end}}
}
# begin_installed is begin after an install.{{if .Manual}} What ran goes on with the new files, and
# nothing else starts.{{end}}
begin_installed() {
{{- if .Manual}}
	case "$1" in enabled\ *) systemctl disable "$STARTS" ;; esac
	case "$1" in *\ active) begin restart ;; *) echo 'installed; ./ctl start runs it' ;; esac
{{- else}}
	begin restart
{{- end}}
}
# halt stops it, and keeps it stopped when the machine starts.
halt() {
	systemctl {{if .Manual}}stop{{else}}disable --now{{end}} "$STARTS"
{{- if .Schedule}}
	systemctl stop "$LABEL.service"
{{- end}}
}
verify_action() {
	case "$1" in
		start|stop|trigger|restart)
			verify_registration "$UNIT"
{{if .Schedule}}			verify_registration "$TIMER"
{{end}}			;;
	esac
}

# Replace only previously managed files.
{{template "copy_in" .}}

# Read manager state before prompting. Refuse states that cannot be replayed.
unit_state() (
	load= active= enabled=
	state=$(systemctl show --property=LoadState,UnitFileState,ActiveState "${1##*/}") || exit 1
	while IFS='=' read -r key value; do
		case "$key" in
			LoadState) load=$value ;;
			ActiveState) active=$value ;;
			UnitFileState) enabled=$value ;;
		esac
	done <<EOF
$state
EOF
	case "$load:$enabled" in
		not-found:) enabled=absent ;;
		loaded:enabled|loaded:disabled|loaded:static) ;;
		*) echo "Cannot restore $1 in state $load:$enabled" >&2; exit 1 ;;
	esac
	# A crashed or restarting service must still accept a fix or an uninstall.
	case "$active" in
		active|inactive) ;;
		activating|reloading) active=active ;;
		deactivating|failed) active=inactive ;;
		*) echo "Cannot restore $1 in state $active" >&2; exit 1 ;;
	esac
	printf '%s %s\n' "$enabled" "$active"
)
previous_state() (
	file="$(record_dir "$1")/{{.ManagerState}}"
	[ -f "$file" ] && [ ! -L "$file" ] || exit 1
	IFS= read -r state <"$file" || exit 1
	case "$state" in
		enabled\ active|enabled\ inactive|disabled\ active|disabled\ inactive|static\ active|static\ inactive|absent\ inactive)
			printf '%s\n' "$state" ;;
		*) exit 1 ;;
	esac
)
check_boot_link() {
	check_parent "$2"
	if [ -e "$2" ] || [ -L "$2" ]; then
		[ -L "$2" ] && [ "$2" -ef "$1" ] || guard_fail "$2"
	fi
}
check_unit_state() {
	check_boot_link "$1" "$5"
	if [ "$3" = uninstall ]; then
		require_approval restore "$1"
	else
		require_approval write "$1" 0644 root:root
	fi
	if has_record "$1"; then
		previous=$(previous_state "$1")
		[ "$previous" = "$4" ] || guard_fail "$1"
	fi
	current=$(unit_state "$1")
	[ "$current" = "$2" ] || { echo "Service state changed: $1" >&2; exit 1; }
}
plan_unit() {
	check_boot_link "$1" "$5"
	printf 'Current registration %s: %s\n' "$1" "$4" >&2
	if [ "$2" = uninstall ]; then
		plan_restore "$1"
		printf 'Stop %s and restore registration (%s)\n' "$1" "$3" >&2
		printf 'Reconcile boot registration at %s and reload systemd\n' "$5" >&2
	else
		plan_write "$1" 0644 root:root
		printf 'Register %s with systemd (%s)\n' "$1" "$2" >&2
	fi
}
{{template "limits_preflight" .}}plan_systemd() {
	service_state= service_before=
	if [ "$1" != uninstall ] || has_record "$UNIT"; then
		service_state=$(unit_state "$UNIT")
		service_before=$service_state
		if has_record "$UNIT"; then service_before=$(previous_state "$UNIT"); fi
		plan_unit "$UNIT" "$1" "$service_before" "$service_state" "$SERVICE_LINK"
	fi
{{if .Schedule}}	timer_state= timer_before=
	if [ "$1" != uninstall ] || has_record "$TIMER"; then
		timer_state=$(unit_state "$TIMER")
		timer_before=$timer_state
		if has_record "$TIMER"; then timer_before=$(previous_state "$TIMER"); fi
		plan_unit "$TIMER" "$1" "$timer_before" "$timer_state" "$TIMER_LINK"
	fi
{{end}}	if [ "$1" = uninstall ]; then
		plan_unlink_shims
		if [ -n "$PURGE" ]; then
			plan_purge
		fi
	else
		printf 'Working directory %s/var (%s:%s 0700)\n' "$ROOT" "$OWNER" "$GROUP" >&2
{{if .Manual}}		printf 'systemctl daemon-reload; %s starts only by ctl start\n' "$STARTS" >&2
{{else}}		printf 'systemctl daemon-reload and restart %s\n' "$STARTS" >&2
		printf 'Enable %s at boot via %s\n' "$STARTS" "{{if .Schedule}}$TIMER_LINK{{else}}$SERVICE_LINK{{end}}" >&2
{{end}}{{if .Schedule}}		printf 'Stop prior resident service and disable its boot link if present: %s\n' "$SERVICE_LINK" >&2
{{end}}	fi
	approve_changes
	[ -z "$service_state" ] || check_unit_state "$UNIT" "$service_state" "$1" "$service_before" "$SERVICE_LINK"
{{if .Schedule}}	[ -z "$timer_state" ] || check_unit_state "$TIMER" "$timer_state" "$1" "$timer_before" "$TIMER_LINK"
{{end}}}
publish_unit() (
	guard_write "$1" 0644 root:root
	file="$(record_dir "$1")/{{.ManagerState}}"
	if [ ! -e "$file" ]; then
		umask 077
		set -C
		printf '%s\n' "$2" >"$file"
	fi
)
resume_unit() {
	[ -n "$2" ] || return 0
	case "$2" in enabled\ *) systemctl enable "${1##*/}" ;; esac
	case "$2" in *\ active) systemctl start "${1##*/}" ;; esac
}
remove_units() {
{{if .Schedule}}	if [ -n "$timer_state" ]; then systemctl disable --now "$LABEL.timer"; fi
{{end}}	if [ -n "$service_state" ]; then
{{if .Schedule}}		systemctl stop "$LABEL.service"
{{else}}		systemctl disable --now "$LABEL"
{{if .HookStop}}		sudo -u "$OWNER" -- /bin/sh "$DIR/ctl" hook stop || true
{{end}}{{end}}		guard_restore "$UNIT"
	fi
{{if .Schedule}}	if [ -n "$timer_state" ]; then guard_restore "$TIMER"; fi
{{end}}	if [ -n "$service_state{{if .Schedule}}$timer_state{{end}}" ]; then
		systemctl daemon-reload
		# systemd remembers that a unit failed, also one that is gone.
		[ -e "$UNIT" ] || systemctl reset-failed "$LABEL.service" 2>/dev/null || :
		resume_unit "$UNIT" "$service_before"
{{if .Schedule}}		resume_unit "$TIMER" "$timer_before"
{{end}}	fi
	unlink_shims
	if [ -n "$PURGE" ]; then purge_runtime; fi
}

{{if .Schedule}}validate_schedule() {
	systemd-analyze calendar -- "$SCHEDULE" >/dev/null
}

render_timer() {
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
	}
}

{{end}}render_unit() {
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
		echo "WorkingDirectory=$(unit_path "$ROOT/var")"
		# The environment files are read by ctl, as the service user, and not by
		# systemd: it may not read below every directory it starts programs in,
		# and the hooks are files there too.
		printf 'ExecStart='
		{{if .EnvFiles}}printf '%s\n' /bin/sh "$DIR/ctl" launch{{else}}command_line{{end}} | {
			set --
			while IFS= read -r a; do set -- "$@" "$a"; done
			exec_line "$@"
		}
		echo
{{if .HookStart}}		printf 'ExecStartPre='; exec_line /bin/sh "$DIR/ctl" hook start; echo
{{end}}{{if .HookStop}}		printf 'ExecStopPost='; exec_line /bin/sh "$DIR/ctl" hook stop; echo
{{end}}{{if not .Schedule}}		echo "Restart={{.RestartSetting}}"
{{if ne .Restart "never"}}		echo "RestartSec=5"
{{end}}{{end}}		echo "TimeoutStopSec={{.StopSeconds}}"
{{range .Limits}}		echo "{{.Line}}"
{{end}}		echo "NoNewPrivileges=true"
		# The program gets these capabilities and no other; none is written
		# as an empty bounding set, which keeps none.
		echo "AmbientCapabilities={{.Capabilities}}"
		echo "CapabilityBoundingSet={{.Capabilities}}"
		# printf, since an echo may read a \ of its own accord.
		printf 'Environment=%s\n' "$(unit_word "PATH=$SERVICE_PATH")"
		# State a program keeps under XDG directories, such as a web
		# server's certificates, stays in var/ with the rest of it.
{{range $key, $dir := .RuntimeEnv}}		printf 'Environment=%s\n' "$(unit_word "{{$key}}=$ROOT/{{$dir}}")"
{{end}}{{if not .Schedule}}		echo
		echo "[Install]"
		echo "WantedBy=multi-user.target"
{{end}}	}
}

write_unit() {
	install -d -o "$OWNER" -g "$GROUP" -m 700 "$ROOT/var"
	body=$(render_unit)
	publish_unit "$UNIT" "$service_before" <<EOF
$body
EOF
{{- if .Schedule}}
	body=$(render_timer)
	publish_unit "$TIMER" "$timer_before" <<EOF
$body
EOF
{{- end}}
	systemctl daemon-reload
}

{{template "link" .}}

{{template "unlink_shims" .}}

check_home
case "${1:-}" in
{{if .Schedule}}install)
	as_root "$@"
	limits_preflight
	validate_schedule
	check_label; confirm_storage "$DIR" '' "$ACCEPT" install; check_files; {{if .AssetDigest}}host_asset_preflight; {{end}}plan_systemd "$@"; install_packages; requires; prepare_binary; stage_binary; copy_in; publish_binary; label_programs; self_signed
	# A resident service of the same label is replaced: stop it and drop its
	# boot link before the oneshot unit takes its name.
	case "$service_state" in
		enabled\ *) systemctl disable --now "$LABEL.service" ;;
		*\ active) systemctl stop "$LABEL.service" ;;
	esac
	write_unit
	begin_installed "$timer_state"
	systemctl --no-pager list-timers "$LABEL.timer"
	notice
	;;
uninstall) as_root "$@"; plan_systemd "$@"; remove_units "$@" ;;
start|restart) as_root "$@"; verify_action "$1"; begin "$1"; notice ;;
stop) as_root "$@"; verify_action "$1"; halt ;;
status) if systemctl is-active --quiet "$STARTS"; then echo "schedule on; $(run_when)"; else echo "schedule paused; $(run_when)"; fi; systemctl --no-pager status "$LABEL.timer" "$LABEL.service" || true; systemctl show -p NRestarts -p CPUQuotaPerSecUSec "$LABEL.service" || true; notice ;;
trigger) as_root "$@"; verify_action "$1"; systemctl start "$LABEL.service" ;;
{{else}}install) as_root "$@"; limits_preflight; check_label; confirm_storage "$DIR" '' "$ACCEPT" install; check_files; {{if .AssetDigest}}host_asset_preflight; {{end}}plan_systemd "$@"; install_packages; requires; prepare_binary; stage_binary; copy_in; publish_binary; label_programs; self_signed; write_unit; begin_installed "$service_state"; say_status; notice ;;
uninstall) as_root "$@"; plan_systemd "$@"; remove_units "$@" ;;
start|restart) as_root "$@"; verify_action "$1"; begin "$1"; notice ;;
stop) as_root "$@"; verify_action "$1"; halt ;;
status) say_status; systemctl --no-pager status "$LABEL" || true; systemctl show -p NRestarts -p CPUQuotaPerSecUSec "$LABEL.service" || true; notice ;;
{{end}}logs) log_options "$@"; show_logs ;;
link) as_root "$@"; link ;;
{{if .BinModule}}bin) shift; bin_main "$@" ;;
{{end}}unlink) as_root "$@"; plan_unlink_shims; approve_changes; unlink_shims ;;
run)
	[ "$(id -u)" != 0 ] || fail_file "run requires a non-root user"
{{if .FiniteLimits}}	echo "The limits do not apply to a run in the foreground." >&2
{{end}}	launch
	;;
{{if .EnvFiles}}launch) launch ;;
{{end}}{{if or .HookStart .HookStop}}hook) run_hook "${2:-}" ;;
{{end}}*) sed -n '2p; 3,/^#$/p' "$0" | sed 's/^# \{0,1\}//' >&2; exit 2 ;;
esac
`

func (systemdManager) registrations(m bundle.Manifest, s hostprogram.Service, label string) []string {
	base := unitRoot + "/" + label
	changes := []string{"Register systemd unit: " + base + ".service"}
	if s.Schedule != "" {
		changes = append(changes, "Register systemd timer: "+base+".timer")
	}
	if m.Manual() {
		return append(changes, "Starts only by ctl start")
	}
	if s.Schedule != "" {
		return append(changes, "Schedule starts now and at every boot")
	}
	changes = append(changes, "Starts now and at every boot")
	return changes
}
