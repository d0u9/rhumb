package deploy

import (
	"cmp"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"text/template"
	"time"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/hostprogram"
	"github.com/d0u9/rhumb/internal/platform"
	"github.com/d0u9/rhumb/internal/runmode"
	"github.com/d0u9/rhumb/internal/schedule"
)

const unitRoot = "/etc/systemd/system"

// selinuxFS is where a kernel with SELinux shows its state.
const selinuxFS = "/sys/fs/selinux"

type systemdManager struct{}

func (systemdManager) name() string { return platform.Systemd }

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

func (s systemdManager) check(m bundle.Manifest, _ hostprogram.Service, _ string) error {
	return cmp.Or(checkSystemdLimits(m.Limits), s.checkRun(m))
}

func (systemdManager) checkRun(m bundle.Manifest) error {
	if m.Start == runmode.StartLogin {
		return errors.New("start: login is not supported by systemd bundles: the unit belongs to the machine, not to a user; write boot or manual")
	}
	return nil
}

// systemdCalendar is an OnCalendar= for each time of s, or none without one.
func systemdCalendar(s *schedule.Schedule) []string {
	if s == nil {
		return nil
	}
	days, date := "", "*-*-*"
	if numbers := s.Days(); len(numbers) > 0 {
		names := make([]string, len(numbers))
		for i, n := range numbers {
			names[i] = time.Weekday(n).String()[:3]
		}
		days = strings.Join(names, ",") + " "
	}
	if len(s.Monthdays) > 0 {
		numbers := make([]string, len(s.Monthdays))
		for i, n := range s.Monthdays {
			numbers[i] = strconv.Itoa(n)
		}
		date = "*-*-" + strings.Join(numbers, ",")
	}
	var out []string
	for _, at := range s.Times() {
		hour := "*"
		if at.Hour != schedule.EveryHour {
			hour = fmt.Sprintf("%02d", at.Hour)
		}
		out = append(out, fmt.Sprintf("%s%s %s:%02d:00", days, date, hour, at.Minute))
	}
	return out
}

func (systemdManager) relabel() bool { return true }

func (systemdManager) systemPath() string {
	return "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
}

// systemdRestart is Restart= for each runmode restart.
var systemdRestart = map[string]string{
	runmode.RestartAlways: "always", runmode.RestartOnFailure: "on-failure", runmode.RestartNever: "no",
}

func (systemdManager) ctl(h hostCtl) ([]byte, error) {
	addSystemdUnits(h)
	h["SystemOwner"] = true
	addAccount(h)
	// A unit without any is given none, so there is nothing to drop, and none
	// may gain any: new_privileges says no more than every unit does.
	h["Capabilities"] = strings.Join(h["M"].(bundle.Manifest).Capabilities, " ")
	h["SELinuxFS"] = selinuxFS
	h["RestartSetting"] = systemdRestart[h["Restart"].(string)]
	addSystemdLimits(h, h["M"].(bundle.Manifest).Limits)
	return executeHost(systemdCtl, h)
}

// addSystemdUnits gives h what the shell of units reads.
func addSystemdUnits(h hostCtl) {
	h["FileMeta"] = "stat -c '%u:%g:%a'"
	h["UnitRoot"] = unitRoot
	// The state of a replaced unit, kept in the record beside it.
	h["ManagerState"] = platform.Systemd
	h["Calendar"] = systemdCalendar(h["M"].(bundle.Manifest).Schedule)
}

func (systemdManager) checkJob(*bundle.Container) error { return nil }

func (systemdManager) job(h hostCtl) ([]byte, error) {
	addSystemdUnits(h)
	return executeHost(systemdJob, h)
}

var systemdJob = systemdCtl.Lookup("job")

var systemdCtl = template.Must(template.Must(template.New("ctl").Parse(hostShell + openFilesShell + systemdLimitShell + systemdJobShell)).Parse(ctlLinux))

// systemdJobShell is the shell of units, in parts: the ctl of a host program is
// made of them, and job is what the ctl of a container needs to be started at
// the times of its schedule.
const systemdJobShell = `{{define "unit_header"}}		echo "# Written by $DIR/ctl. Do not edit: rebuild the bundle."
		echo "$MARK"
		echo "[Unit]"
		echo "Description={{.M.Service}} {{.M.Node}}/{{.M.Instance}}"{{end}}
{{define "unit_names"}}UNIT="{{.UnitRoot}}/$LABEL.service"
SERVICE_LINK="${UNIT%/*}/multi-user.target.wants/$LABEL.service"
{{- if .Schedule}}
TIMER="{{.UnitRoot}}/$LABEL.timer"
TIMER_LINK="${TIMER%/*}/timers.target.wants/$LABEL.timer"
{{- end}}
# STARTS is the unit that boot and ctl start and stop.
STARTS="$LABEL.{{if .Schedule}}timer{{else}}service{{end}}"{{end}}
{{define "unit_words"}}# systemd takes a path setting as the rest of the line, unquoted, and expands
# % in it.
unit_path() { printf %s "$1" | sed -e 's/%/%%/g'; }

# systemd reads a quoted word with C-style escapes and expands %.
unit_word() { printf '"%s"' "$(printf %s "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g' -e 's/%/%%/g')"; }
# exec_line writes a command. In its arguments, but not in the path of the
# program, systemd also expands $.
exec_line() {
	unit_word "$1"; shift
	for a; do printf ' %s' "$(unit_word "$(printf %s "$a" | sed -e 's/[$]/$$/g')")"; done
}{{end}}
{{define "unit_state_of_program"}}# run_state reads the state of the program itself, a scheduled one's last run.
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
}{{end}}
{{define "unit_runs"}}# begin start|restart runs what ctl starts, and has boot start it too unless it
# is started by hand.
begin() {
{{- if not .Manual}}
	systemctl enable "$STARTS"
{{- end}}
	systemctl "$1" "$STARTS"
{{- if .Schedule}}
	PAUSED=
{{- else}}
	watch_start
{{- end}}
}
# begin_installed is begin after an install.{{if .Manual}} What ran goes on with the new files, and
# nothing else starts.{{end}}
begin_installed() {
{{- if .Manual}}
	case "$1" in enabled\ *) systemctl disable "$STARTS" ;; esac
	case "$1" in *\ active) begin restart ;; *) echo 'installed; ./ctl start {{if .Schedule}}starts its schedule{{else}}runs it{{end}}' ;; esac
{{- else}}
	begin restart
{{- end}}
}
# halt stops it, and keeps it stopped when the machine starts.
halt() {
	systemctl {{if .Manual}}stop{{else}}disable --now{{end}} "$STARTS"
{{- if .Schedule}}
	cut_short=$(is_running && echo 1 || :)
	systemctl stop "$LABEL.service"
	# A run that ctl ended has not failed, which systemd would go on to say.
	[ -z "$cut_short" ] || systemctl reset-failed "$LABEL.service" 2>/dev/null || :
{{- end}}
}
{{- if .Schedule}}
schedule_on() { systemctl is-active --quiet "$STARTS"; }
# trigger runs it now, and fails when that run does.
trigger() { systemctl start "$LABEL.service"; }
# pause_schedule keeps a run from beginning during an install, and lets one in
# progress go on. resume_schedule undoes it when the install does not get to the end.
PAUSED=
pause_schedule() {
	schedule_on || return 0
	PAUSED=yes
	systemctl stop "$STARTS"
}
resume_schedule() { [ -z "$PAUSED" ] || systemctl start "$STARTS"; }
{{- end}}
verify_action() {
	case "$1" in
		start|stop|trigger|restart)
			verify_registration "$UNIT"
{{if .Schedule}}			verify_registration "$TIMER"
{{end}}			;;
	esac
}{{end}}
{{define "unit_plans"}}# Read manager state before prompting. Refuse states that cannot be replayed.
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
}{{end}}
{{define "plan_systemd"}}plan_systemd() {
{{if not .Schedule}}	if [ "$1" != uninstall ] && has_record "${UNIT%.service}.timer"; then
		echo "$LABEL runs on a schedule here, and this bundle keeps it running. Run $DIR/ctl uninstall first; it keeps the data." >&2
		exit 1
	fi
{{end}}	service_state= service_before=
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
{{if .Job}}		:
{{else}}		plan_unlink_shims
		if [ -n "$PURGE" ]; then
			plan_purge
		fi
{{end}}	else
{{if .Job}}		printf 'Run %s as %s\n' "$DIR/ctl" "$OWNER" >&2
{{else}}		printf 'Working directory %s/var (%s:%s 0700)\n' "$ROOT" "$OWNER" "$GROUP" >&2
{{end}}{{if .Manual}}		printf 'systemctl daemon-reload; %s starts only by ctl start\n' "$STARTS" >&2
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
{{if .Schedule}}	if [ -n "$timer_state" ]; then
		systemctl disable --now "$LABEL.timer"
		# When it last ran, which would make a later install catch up. An older
		# systemd cannot forget it, and then it stays.
		systemctl clean --what=state "$LABEL.timer" 2>/dev/null || :
	fi
{{end}}	if [ -n "$service_state" ]; then
{{if .Schedule}}		systemctl stop "$LABEL.service"
{{else}}		systemctl disable --now "$LABEL"
{{if .HookStop}}		become "$OWNER" /bin/sh "$DIR/ctl" hook stop || true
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
{{if not .Job}}	unlink_shims
	if [ -n "$PURGE" ]; then purge_runtime; fi
{{end}}}{{end}}
{{define "write_unit"}}write_unit() {
{{if not .Job}}	install -d -o "$OWNER" -g "$GROUP" -m 700 "$ROOT/var"
{{end}}	body=$(render_unit)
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
}{{end}}
{{define "render_timer"}}render_timer() {
	{
{{template "unit_header" .}}
		echo
		echo "[Timer]"
{{range .Calendar}}		echo "OnCalendar={{.}}"
{{end}}		echo "Persistent={{.M.Schedule.CatchUp}}"
		# Not up to a minute late, which is the default.
		echo "AccuracySec=1s"
		echo "Unit=$LABEL.service"
		echo
		echo "[Install]"
		echo "WantedBy=timers.target"
	}
}{{end}}
{{define "job"}}{{template "protected" .}}
OWNER=${CALLER:-$(id -un)}
GROUP=$(id -gn "$OWNER")
{{template "unit_names" .}}
{{template "unit_words" .}}
{{template "unit_state_of_program" .}}
{{template "unit_runs" .}}
{{template "unit_plans" .}}
{{template "plan_systemd" .}}
{{template "render_timer" .}}

render_unit() {
	{
{{template "unit_header" .}}
		echo "Wants=network-online.target"
		echo "After=network-online.target"
		echo
		echo "[Service]"
		echo "Type=oneshot"
		echo "User=$OWNER"
		echo "Group=$GROUP"
		echo "WorkingDirectory=$(unit_path "$DIR")"
		printf 'ExecStart='; exec_line /bin/sh "$DIR/ctl" launch; echo
		# Longer than the container has to stop, which ctl waits for.
		echo "TimeoutStopSec={{.JobStopSeconds}}"
		job_environment | while IFS= read -r setting; do
			printf 'Environment=%s\n' "$(unit_word "$setting")"
		done
	}
}
{{template "write_unit" .}}
# job_preflight stops a command that changes the schedule when it could not.
job_preflight() {
	{{.ManagerPresent}} || { echo "the schedule is kept by {{.Manager}}, which does not run this machine. Nothing was changed." >&2; exit 1; }
	[ "$(id -u)" = 0 ] || { echo "the schedule is kept by {{.Manager}} for the whole machine: run this as root, through sudo or doas. Nothing was changed." >&2; exit 1; }
}
job_plan() { plan_systemd "$@"; }
job_install() { write_unit; begin_installed "$timer_state"; }
job_remove() { remove_units; }
job_start() { verify_action "$1"; begin "$1"; }
job_stop() { verify_action stop; halt; }
job_trigger() { verify_action trigger; trigger; }
job_status() { systemctl --no-pager status "$LABEL.timer" "$LABEL.service" || true; }
job_logs() { journalctl --no-pager -u "$LABEL" -n "$LINES" ${FOLLOW:+-f}; }
{{end}}`

const ctlLinux = `#!/bin/sh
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
# as {{with .Account}}{{.}}{{else}}the user who runs install through sudo or doas{{end}}, with DIR/{{.RuntimeDir}}/var as its working directory.
set -eu

OWN_ARGUMENTS='{{if .BinModule}}bin{{end}}{{if or .HookStart .HookStop}} hook{{end}}'
{{template "host_takes" .}}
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
{{template "unit_names" .}}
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
{{template "machine_tools" .}}{{template "caller" .}}{{if .Account}}# The user the service runs as, whoever runs ctl.
OWNER={{.Owner}}
GROUP={{.OwnerGroup}}
{{else}}OWNER=${CALLER:-$(stat -c %U "$HERE")}
if [ -n "$CALLER" ]; then GROUP=$(id -gn "$OWNER"); else GROUP=$(stat -c %G "$HERE"); fi
# An installed service keeps its user, whoever runs ctl.
if [ -d "$ROOT/var" ] && [ ! -L "$ROOT/var" ]; then
	current=$(stat -c %U "$ROOT/var")
	if [ "$current" = UNKNOWN ]; then
		echo "$ROOT/var belongs to a user this machine does not have. Create that user, or give the directory to the service user." >&2
		exit 1
	fi
	if [ "$current" != root ]; then OWNER=$current; GROUP=$(stat -c %G "$ROOT/var"); fi
fi
{{end}}# The commands link puts on a PATH are for a person: whoever has ctl run as root,
# when the service runs as an account of its own.
SHIM_OWNER=$OWNER SHIM_GROUP=$GROUP
{{if .Account}}if [ -n "$CALLER" ]; then SHIM_OWNER=$CALLER SHIM_GROUP=$(id -gn "$CALLER"); fi
{{end}}SHIM_HOME=$(getent passwd "$SHIM_OWNER" | cut -d: -f6)
SHIMS={{.Commands}}
{{if .SharedCommands}}SHIM_OWNER=root SHIM_GROUP=root
{{end}}EXPOSE="{{.Expose}}"
# A shim and a unit carry this line, which is how unlink and gc know they are
# this bundle's.
MARK="# {{.Tool}}-bundle: $DIR"

{{template "command_line" .}}
{{template "environment" .}}

{{template "unit_words" .}}

# unsafe_in OWNER FIND-ARGUMENTS prints what belongs to neither root nor the user with
# the number OWNER, or can be written by others.
unsafe_in() {
	allowed=$1
	shift
	find "$@" \( ! -user root ! -user "$allowed" -o -perm /022 -o -type l \) -print
}
# check_unpacked refuses a bundle that somebody other than root or CALLER could have
# changed. CALLER chose to have this ctl run as root, so files of CALLER are as good as
# root's. The ctl and the programs installed in DIR belong to root alone.
check_unpacked() {
	[ "$HERE" != "$DIR" ] || return 0
	unsafe=$(unsafe_in "${CALLER_UID:-0}" "$HERE" "$@") || fail_file "$HERE"
	[ -n "$unsafe" ] || return 0
	file=$(printf '%s\n' "$unsafe" | head -n 1)
	if [ -L "$file" ]; then
		echo "Refusing to run this bundle as root: $file is a symbolic link, and a bundle has none. Export it again." >&2
		exit 1
	fi
	case $(stat -c %u "$file") in
	0 | "${CALLER_UID:-0}") why='can be written by users other than its owner' fix='chmod -R go-w' ;;
	*) why="belongs to $(stat -c %U "$file"), and not to root${CALLER:+ or $CALLER}" fix="chown -R ${CALLER:-root}" ;;
	esac
	# The command is there to be pasted, whatever is in the path.
	path=$(printf '%s.' "$HERE" | sed "s/'/'\\\\''/g")
	printf "Refusing to run this bundle as root: %s %s.\nLook at what is in it, then, as root:\nRUN  %s '%s'\n" "$file" "$why" "$fix" "${path%.}" >&2
	exit 1
}
as_root() {
	[ "$(id -u)" = 0 ] || { echo "Run this as root, through sudo or doas." >&2; exit 1; }
	[ "$(id -u "$OWNER")" != 0 ] || {
		echo "Nothing says which user the service runs as, and it does not run as root. Run this through sudo or doas as that user, or write account in the instance's deploy. Nothing was changed." >&2
		exit 1
	}
	check_parent "$ROOT/var/data"
	check_unpacked "$HERE/ctl" -maxdepth 0
	for target in "$DIR" "$DIR/ctl" "$DIR/{{.Managed}}" "$ROOT" "$ROOT/bin"; do
		[ -e "$target" ] || continue
		unsafe=$(unsafe_in 0 "$target" -maxdepth 0) || fail_file "$target"
		[ -z "$unsafe" ] || fail_file "$target"
	done
}
{{if .Capabilities}}# check_capabilities stops an install that gives a right this machine does not have:
# systemd leaves it out of the unit's without an error.
check_capabilities() {
	known=$(systemd-analyze capability 2>/dev/null) || {
		echo "This machine's systemd does not say which capabilities it has. The program goes without any of these it does not know: {{.Capabilities}}" >&2
		return 0
	}
	for name in {{.Capabilities}}; do
		printf '%s\n' "$known" | grep -qiw -- "$name" || {
			echo "capabilities: this machine has no $name (systemd-analyze capability). Nothing was changed." >&2
			exit 1
		}
	done
}
{{end}}{{if .Account}}{{template "account" .}}
check_account() {
	check_user
	group=$(getent group "$GROUP" | cut -d: -f3)
	[ "$group" = {{.RunsAs.GID}} ] || refuse_account "the group $GROUP has the gid ${group:-of no group here}, and the node's file says {{.RunsAs.GID}}"
	[ -d "$ROOT/var" ] || return 0
	kept=$(stat -c %u:%g "$ROOT/var")
	former=${kept%:*}
	# Root's is what an install left that did not get to the end: no service ran.
	[ "$former" = 0 ] || [ "$kept" = {{.RunsAs.UID}}:{{.RunsAs.GID}} ] || {
		echo "What the service keeps belongs to the uid $former and the gid ${kept#*:}, and $OWNER has {{.RunsAs.UID}} and {{.RunsAs.GID}}. Nothing was changed." >&2
		echo "Stop it with ./ctl stop, give them to $OWNER, then install again:" >&2
		echo "  sudo find '$ROOT' -mindepth 1 -user $former -exec chown -h {{.RunsAs.UID}}:{{.RunsAs.GID}} {} +" >&2
		exit 1
	}
}
{{end}}# check_label stops before any change when SELinux would keep systemd from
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
	scope=$(printf '%s' "{{if .M.DirRoot}}${DIR%/*}{{else}}$DIR{{end}}" | sed 's/[].[*^$+?(){}|\\]/\\&/g'){{if .M.DirRoot}}'/[^/]+'{{end}}
	cat >&2 <<EOF
SELinux would keep systemd from starting programs in $ROOT/bin (label $label).
Nothing was changed. Add this rule once on this machine, then install again:

  sudo semanage fcontext -a -t bin_t '$scope/{{.RuntimeDir}}/bin(/.*)?'

semanage is one of the tools for managing the SELinux policy, which your distribution
may hold in a package of their own.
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
{{template "unit_state_of_program" .}}
show_logs() { journalctl --no-pager -u "$LABEL" -n "$LINES" ${FOLLOW:+-f}; }
{{template "run" .}}
{{template "unit_runs" .}}

# Replace only previously managed files.
{{template "copy_in" .}}

{{template "unit_plans" .}}
{{template "limits_preflight" .}}{{template "plan_systemd" .}}

{{if .Schedule}}{{template "render_timer" .}}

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

{{template "write_unit" .}}

{{template "link" .}}

{{template "unlink_shims" .}}

check_home
case "${1:-}" in
{{if .Schedule}}install)
	as_root "$@"{{if .Account}}; check_account{{end}}{{if .Capabilities}}; check_capabilities{{end}}
	limits_preflight
	{{if and .MachineTools (not .HasPackages)}}check_tools; {{end}}check_label; confirm_storage "$DIR" '' "$ACCEPT" install; check_files; {{if .AssetDigest}}host_asset_preflight; {{end}}plan_systemd "$@"; install_packages; {{if and .MachineTools .HasPackages}}check_tools; {{end}}requires; prepare_binary; pause_schedule; stage_binary; copy_in; publish_binary; label_programs; self_signed
	# A resident service of the same label is replaced: stop it and drop its
	# boot link before the oneshot unit takes its name. With a timer it is a run in
	# progress, which goes on.
	has_record "$TIMER" || case "$service_state" in
		enabled\ *) systemctl disable --now "$LABEL.service" ;;
		*\ active) systemctl stop "$LABEL.service" ;;
	esac
	write_unit
	begin_installed "$timer_state"
	say_status
	systemctl --no-pager list-timers "$LABEL.timer"
	notice
	;;
uninstall) as_root "$@"; plan_systemd "$@"; remove_units "$@" ;;
start|restart) as_root "$@"; verify_action "$1"; begin "$1"; notice ;;
stop) as_root "$@"; verify_action "$1"; halt ;;
status) say_status; systemctl --no-pager status "$LABEL.timer" "$LABEL.service" || true; systemctl show -p NRestarts -p CPUQuotaPerSecUSec "$LABEL.service" || true; notice ;;
trigger) as_root "$@"; verify_action "$1"; trigger ;;
{{else}}install) as_root "$@"; {{if .Account}}check_account; {{end}}{{if .Capabilities}}check_capabilities; {{end}}limits_preflight; {{if and .MachineTools (not .HasPackages)}}check_tools; {{end}}check_label; confirm_storage "$DIR" '' "$ACCEPT" install; check_files; {{if .AssetDigest}}host_asset_preflight; {{end}}plan_systemd "$@"; install_packages; {{if and .MachineTools .HasPackages}}check_tools; {{end}}requires; prepare_binary; stage_binary; copy_in; publish_binary; label_programs; self_signed; write_unit; begin_installed "$service_state"; say_status; notice ;;
uninstall) as_root "$@"; plan_systemd "$@"; remove_units "$@" ;;
start|restart) as_root "$@"; verify_action "$1"; begin "$1"; notice ;;
stop) as_root "$@"; verify_action "$1"; halt ;;
status) say_status; systemctl --no-pager status "$LABEL" || true; systemctl show -p NRestarts -p CPUQuotaPerSecUSec "$LABEL.service" || true; notice ;;
{{end}}logs) log_options "$@"; show_logs ;;
link) as_root "$@"; {{if and .Account (not .SharedCommands)}}[ -n "$CALLER" ] || { echo "Nothing says whose commands these are to be. Run this through sudo or doas as that user. Nothing was changed." >&2; exit 1; }; {{end}}link ;;
{{if .BinModule}}bin) shift; bin_main "$@" ;;
{{end}}unlink) as_root "$@"; plan_unlink_shims; approve_changes; unlink_shims ;;
run)
	[ "$(id -u)" != 0 ] || fail_file "run requires a non-root user"
{{if .FiniteLimits}}	echo "The limits do not apply to a run in the foreground." >&2
{{end}}	launch
	;;
{{if .EnvFiles}}launch) launch ;;
{{end}}{{if or .HookStart .HookStop}}hook) run_hook "${2:-}" ;;
{{end}}*) print_help >&2; exit 2 ;;
esac
`

func (systemdManager) registrations(m bundle.Manifest, label string) []string {
	base := unitRoot + "/" + label
	changes := []string{"Register systemd unit: " + base + ".service"}
	if m.Schedule != nil {
		changes = append(changes, "Register systemd timer: "+base+".timer")
	}
	return append(changes, startPlan(m, "boot"))
}
