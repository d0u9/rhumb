package deploy

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/template"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/hostprogram"
	"github.com/d0u9/rhumb/internal/limits"
	"github.com/d0u9/rhumb/internal/platform"
	"github.com/d0u9/rhumb/internal/runmode"
	"github.com/d0u9/rhumb/internal/schedule"
)

// maxExitTimeOut is the longest ExitTimeOut launchd keeps for a job of a user, in
// seconds. It takes a longer one without a word and prints this as the job's
// timeout. The manual does not say so; seen on macOS 26.
const maxExitTimeOut = 60

// lowPorts is the one capability a program of any user has on macOS already: to
// listen below 1024, though only on all addresses of the machine together.
const lowPorts = "CAP_NET_BIND_SERVICE"

const agentDir = "Library/LaunchAgents"

type launchdManager struct{}

func (launchdManager) name() string { return platform.Launchd }

func (launchdManager) present() string { return "command -v launchctl >/dev/null 2>&1" }

// check refuses what a launchd agent cannot carry, in the order Build has
// always checked it.
func (l launchdManager) check(m bundle.Manifest, svc hostprogram.Service, platform string) error {
	if err := l.checkRun(m); err != nil {
		return err
	}
	if m.StopTimeout != "" && m.StopSeconds() > maxExitTimeOut {
		return fmt.Errorf("stop_timeout %s: launchd kills a program %d seconds after it asked it to stop, whatever its plist says; write 60s or less, or leave it out",
			m.StopTimeout, maxExitTimeOut)
	}
	for _, name := range m.Capabilities {
		if name != lowPorts {
			return fmt.Errorf("capabilities: %s has nothing like %s to give a program", platform, name)
		}
	}
	if m.Fixed() {
		return errors.New("new_privileges: false is not supported by launchd bundles: nothing keeps their programs from starting one that has more rights; leave it out")
	}
	if len(svc.Packages) != 0 {
		return errors.New("packages are not supported by launchd bundles: rhumb installs none there; write host.platforms.darwin with packages: {} and a source it has")
	}
	// Its own limits are per process or per user, and one on memory only
	// says whose to take first: none holds for a whole program.
	finite := slices.DeleteFunc(m.Limits.Finite(), func(key string) bool { return key == "open_files" })
	if len(finite) > 0 {
		return fmt.Errorf("limits %s: launchd cannot limit a program with the processes it starts; remove them, or write %s for this one",
			strings.Join(finite, ", "), limits.Unlimited)
	}
	return nil
}

func (launchdManager) checkRun(m bundle.Manifest) error {
	if m.Start == runmode.StartBoot {
		return errors.New("start: boot is not supported by launchd bundles: they belong to a user, whose login starts them; write login or manual")
	}
	if m.Schedule != nil && m.Schedule.CatchUp {
		return errors.New("schedule: catch_up is not supported by launchd bundles: launchd makes up for a time the machine slept through, and not for one while it was off or the user logged out; leave catch_up out, or write this instance a schedule of its own without it")
	}
	return nil
}

// launchdCalendar is a StartCalendarInterval entry for each time of s on each
// of its days, or none without one. A key that is left out stands for all its
// values.
func launchdCalendar(s *schedule.Schedule) []string {
	if s == nil {
		return nil
	}
	entry := func(key string, value int) string {
		return "<key>" + key + "</key><integer>" + strconv.Itoa(value) + "</integer>"
	}
	days := []string{""}
	if numbers := s.Days(); len(numbers) > 0 {
		days = nil
		for _, n := range numbers {
			days = append(days, entry("Weekday", n))
		}
	}
	if len(s.Monthdays) > 0 {
		days = nil
		for _, n := range s.Monthdays {
			days = append(days, entry("Day", n))
		}
	}
	var out []string
	for _, day := range days {
		for _, at := range s.Times() {
			hour := ""
			if at.Hour != schedule.EveryHour {
				hour = entry("Hour", at.Hour)
			}
			out = append(out, "<dict>"+day+hour+entry("Minute", at.Minute)+"</dict>")
		}
	}
	return out
}

func (launchdManager) relabel() bool { return false }

func (launchdManager) systemPath() string { return "/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin" }

// launchdKeepAlive is the KeepAlive of a plist for each runmode restart. The
// job runs once as it is loaded, whichever it is.
var launchdKeepAlive = map[string]string{
	runmode.RestartAlways:    "<true/>",
	runmode.RestartOnFailure: "<dict><key>SuccessfulExit</key><false/></dict>",
	runmode.RestartNever:     "<false/>",
}

func (launchdManager) ctl(h hostCtl) ([]byte, error) {
	addLaunchdJob(h, h["StopSeconds"].(int))
	addAccount(h)
	if l := h["M"].(bundle.Manifest).Limits; l != nil && l.OpenFiles != nil {
		h["OpenFiles"] = l.OpenFiles.Max
	}
	h["KeepAlive"] = launchdKeepAlive[h["Restart"].(string)]
	// launchd has no environment file and no hook of its own: ctl launch does
	// both around the program.
	h["Launch"] = h["EnvFiles"] != "" || h["HookStart"] != "" || h["HookStop"] != ""
	return executeHost(launchdCtl, h)
}

// addLaunchdJob gives h what the shell of a job reads, one that launchd gives
// stop seconds to end, or as many as it gives.
func addLaunchdJob(h hostCtl, stop int) {
	stop = min(stop, maxExitTimeOut)
	h["AgentDir"] = agentDir
	h["FileMeta"] = "stat -f '%u:%g:%Lp'"
	h["ExitTimeOut"] = stop
	// A little longer than launchd gives the program before it kills it.
	h["StopTenths"] = 10 * (stop + 5)
	h["Calendar"] = launchdCalendar(h["M"].(bundle.Manifest).Schedule)
}

// checkJob refuses a mount that needs root to install, since a job belongs to
// the user who installs it.
func (launchdManager) checkJob(c *bundle.Container) error {
	for _, mount := range c.Mounts {
		if mount.Owner != "" {
			return fmt.Errorf("schedule: the owner of mount %s makes install run as root, and launchd keeps the schedule of a user; leave owner out", mount.Target)
		}
	}
	return nil
}

func (launchdManager) job(h hostCtl) ([]byte, error) {
	addLaunchdJob(h, h["JobStopSeconds"].(int))
	return executeHost(launchdJob, h)
}

var launchdJob = launchdCtl.Lookup("job")

var launchdCtl = template.Must(template.Must(template.New("ctl").Parse(hostShell + launchdJobShell)).Parse(ctlDarwin))

// launchdJobShell is the shell of a launchd job, in parts: the ctl of a host
// program is made of them, and job is what the ctl of a container needs to be
// started at the times of its schedule.
const launchdJobShell = `{{define "plist_names"}}# A plist in LaunchAgents is loaded at every login. One beside ctl is loaded by
# ctl alone. PLIST is the one install writes, and FORMER the one it did when the
# service started the other way.
AGENT="$HOME/{{.AgentDir}}/$LABEL.plist"
SESSION="$DIR/$LABEL.plist"
{{- if .Manual}}
PLIST=$SESSION FORMER=$AGENT
{{- else}}
PLIST=$AGENT FORMER=$SESSION
{{- end}}{{end}}
{{define "write_plist"}}# launchd opens these logs itself. Reject links before stopping a service
# or changing any plist.
plan_plist() {
{{- if .Job}}
	[ ! -L "$JOB_LOG" ] && { [ ! -e "$JOB_LOG" ] || [ -f "$JOB_LOG" ]; } || guard_fail "$JOB_LOG"
{{- else}}
	for path in "$ROOT" "$ROOT/var" "$ROOT/var/log"; do
		[ ! -L "$path" ] && { [ ! -e "$path" ] || [ -d "$path" ]; } || fail_file "$path"
	done
	for path in "$ROOT/var/log/out.log" "$ROOT/var/log/err.log"; do
		[ ! -L "$path" ] && { [ ! -e "$path" ] || [ -f "$path" ]; } || fail_file "$path"
	done
{{- end}}
	plan_write "$PLIST" 0644 current
	plan_restore "$FORMER"
}

# in_use is the plist launchd loaded this program from.
in_use() { if has_record "$FORMER"; then echo "$FORMER"; else echo "$PLIST"; fi; }

write_plist() {
	mkdir -p {{if not .Job}}"$ROOT/var/log" {{end}}"${PLIST%/*}"
	content=$(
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
		{{if or .Job .Launch}}printf '%s\n' /bin/sh "$DIR/ctl" launch{{else}}command_line{{end}} | while IFS= read -r a; do
			printf '\t\t<string>%s</string>\n' "$(printf %s "$a" | xml)"
		done
		cat <<EOF
	</array>
	<key>WorkingDirectory</key><string>$(printf %s "{{if .Job}}$DIR{{else}}$ROOT/var{{end}}" | xml)</string>
	<key>EnvironmentVariables</key>
	<dict>
{{if .Job}}$(job_environment | xml | sed -e 's/^\([^=]*\)=\(.*\)$/		<key>\1<\/key><string>\2<\/string>/')
{{else}}		<key>PATH</key><string>$(printf %s "$SERVICE_PATH" | xml)</string>
{{range $key, $dir := .RuntimeEnv}}		<key>{{$key}}</key><string>$(printf %s "$ROOT/{{$dir}}" | xml)</string>
{{end}}{{end}}	</dict>
{{if .Schedule}}	<key>StartCalendarInterval</key>
	<array>
{{range .Calendar}}		{{.}}
{{end}}	</array>
{{else}}	<key>RunAtLoad</key><true/>
	<key>KeepAlive</key>{{.KeepAlive}}
{{end}}{{with .OpenFiles}}	<key>SoftResourceLimits</key><dict><key>NumberOfFiles</key><integer>{{.}}</integer></dict>
	<key>HardResourceLimits</key><dict><key>NumberOfFiles</key><integer>{{.}}</integer></dict>
{{end}}	<key>ExitTimeOut</key><integer>{{.ExitTimeOut}}</integer>
	<key>StandardOutPath</key><string>$(printf %s "{{if .Job}}$JOB_LOG{{else}}$ROOT/var/log/out.log{{end}}" | xml)</string>
	<key>StandardErrorPath</key><string>$(printf %s "{{if .Job}}$JOB_LOG{{else}}$ROOT/var/log/err.log{{end}}" | xml)</string>
</dict>
</plist>
EOF
	)
	printf '%s\n' "$content" | guard_write "$PLIST" 0644 current
}{{end}}
{{define "job_state"}}loaded() { launchctl print "$DOMAIN/$LABEL" >/dev/null 2>&1; }

# launchd remembers that a label is stopped, and does not load it at login.
stopped() { launchctl print-disabled "$DOMAIN" 2>/dev/null | grep -Fq -e "\"$LABEL\" => disabled" -e "\"$LABEL\" => true"; }

# run_state reads what launchd says of the job. One it is to start again has no
# process for a while, whatever the state is called.
run_state() (
	job=$(launchctl print "$DOMAIN/$LABEL" 2>/dev/null) || {
		if [ -f "$PLIST" ]; then echo 'ended 0'; else echo absent; fi
		exit 0
	}
	value() { printf '%s\n' "$job" | sed -n "s/^$(printf '\t')$1 = \([^:]*\).*/\1/p" | head -n 1; }
	pid=$(value pid)
	if [ -n "$pid" ]; then echo "running $pid"; exit 0; fi
{{- if .Schedule}}
	# Due, and held back because it ran a moment ago.
	if [ "$(value state)" = 'spawn scheduled' ]; then echo restarting; exit 0; fi
{{- end}}
	code=$(value 'last exit code')
	case $code in
	'(never exited)') code=0 ;;
	# Killed: launchd then gives a signal or a reason, and no exit code.
	'' | *[!0-9]*) code=128 ;;
	esac
{{- if eq .Restart "always"}}
	echo restarting
{{- else if eq .Restart "on-failure"}}
	if [ "$code" = 0 ]; then echo 'ended 0'; else echo restarting; fi
{{- else}}
	echo "ended $code"
{{- end}}
)
run_when() {
{{- if .Manual}}
	echo 'starts only by ./ctl start'
{{- else}}
	if stopped; then echo 'does not start at login until ./ctl start'; else echo 'starts at login'; fi
{{- end}}
}{{end}}
{{define "job_runs"}}# begin loads the plist, which starts the {{if .Schedule}}schedule{{else}}program{{end}}.
begin() {
	launchctl enable "$DOMAIN/$LABEL"
	launchctl bootstrap "$DOMAIN" "$PLIST"
{{- if .Schedule}}
	PAUSED=
{{- else}}
	watch_start
{{- end}}
}
{{- if .Schedule}}
schedule_on() { loaded; }
# begin_schedule starts it unless it is on. One that is goes on, and so does a
# run in progress.
begin_schedule() { if loaded; then check_loaded; else begin; fi; }
# check_idle stops an install during a run, which launchd would end: it reads a
# changed job only once it has let go of the old one.
check_idle() {
	is_running || return 0
	echo "$LABEL is running now, and an install would end that run. Install once it has ended, or run ./ctl stop first. Nothing was changed." >&2
	exit 1
}
# pause_schedule keeps a run from beginning during an install. One that began since
# check_idle ends first. resume_schedule undoes it when the install does not get to
# the end.
PAUSED=
pause_schedule() {
	loaded || return 0
	! is_running || echo "waiting for a run of $LABEL to end" >&2
	while is_running; do sleep 1; done
	PAUSED=$(in_use)
	unload
}
resume_schedule() {
	[ -n "$PAUSED" ] && [ -f "$PAUSED" ] && ! loaded || return 0
	launchctl bootstrap "$DOMAIN" "$PAUSED" || :
}
# runs prints how often launchd has started the job since it was loaded.
runs() { launchctl print "$DOMAIN/$LABEL" 2>/dev/null | sed -n "s/^$(printf '\t')runs = \([0-9]*\)$/\1/p" | head -n 1; }
# trigger runs it now, and fails when that run does.
trigger() {
	loaded || { echo 'the schedule is paused, and launchd runs only what it has loaded: run ./ctl start first' >&2; exit 1; }
	check_loaded
	if ! is_running; then
		before=$(runs)
		launchctl kickstart "$DOMAIN/$LABEL"
		# launchd holds a job back that it started less than 10 seconds ago.
		waited=0
		while [ "$(runs)" = "$before" ]; do
			[ "$waited" -lt 30 ] || { echo 'launchd has not started the run' >&2; exit 1; }
			sleep 1
			waited=$((waited + 1))
		done
	fi
	while is_running; do sleep 1; done
	loaded || { echo 'the schedule was stopped, and the run with it' >&2; exit 1; }
	set -- $(run_state)
	[ "${2:-0}" = 0 ] || { echo "the run failed with exit code $2" >&2; exit 1; }
}
{{- end}}
# halt stops it, and keeps it stopped at login.
halt() {
{{- if not .Manual}}
	launchctl disable "$DOMAIN/$LABEL"
{{- end}}
	unload
}

# A matching launchd label alone does not establish ownership.
check_loaded() { verify_registration "$(in_use)"; }

# unload stops the program. bootout returns before it is gone, and may call that
# an error. Whether it is gone is what counts, so wait and look: a start right
# after would still see it loaded and do nothing.
unload() {
	loaded || return 0
	check_loaded
	launchctl bootout "$DOMAIN/$LABEL" || :
	n=0
	while loaded && [ "$n" -lt {{.StopTenths}} ]; do sleep 0.1; n=$((n + 1)); done
	! loaded || { echo "launchd still runs $LABEL {{.ExitTimeOut}} seconds after it was asked to stop it" >&2; exit 1; }
}
check_installed() {
	[ -f "$PLIST" ] || { echo 'not installed; run ./ctl install' >&2; exit 1; }
	verify_registration "$PLIST"
}
# show_job prints what launchd itself says of the job.
show_job() { launchctl print "$DOMAIN/$LABEL" | grep -E "^$(printf '\t')(state|pid|last exit code) =" | sed 's/^[[:space:]]*//'; }
remove_plists() {
	unload
	# Another service of this label is not to be born stopped.
	if stopped; then launchctl enable "$DOMAIN/$LABEL"; fi
	guard_restore "$AGENT"
	guard_restore "$SESSION"
}{{end}}
{{define "job"}}{{template "protected" .}}
DOMAIN="gui/$(id -u)"
OWNER=$(id -un)
JOB_LOG="$DIR/.{{.Tool}}-schedule.log"
{{template "plist_names" .}}
xml() { sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g'; }
{{template "write_plist" .}}
{{template "job_state" .}}
{{template "job_runs" .}}
# job_preflight stops a command that changes the schedule when it could not.
job_preflight() {
	{{.ManagerPresent}} || { echo "the schedule is kept by {{.Manager}}, which does not run this machine. Nothing was changed." >&2; exit 1; }
	[ "$(id -u)" != 0 ] || { echo "the schedule is kept by {{.Manager}} for the user it runs as: run this without sudo. Nothing was changed." >&2; exit 1; }
	[ "$1" != install ] || check_idle
}
job_plan() {
	if [ "$1" = uninstall ]; then plan_restore "$AGENT"; plan_restore "$SESSION"; else plan_plist; fi
	approve_changes
}
job_install() {
	was=$PAUSED
	write_plist
	guard_restore "$FORMER"
{{- if .Manual}}
	if [ -n "$was" ]; then begin; else echo 'installed; ./ctl start {{if .Schedule}}starts its schedule{{else}}runs it{{end}}'; fi
{{- else}}
	begin
{{- end}}
}
job_remove() { remove_plists; }
job_start() { verify_registration "$PLIST"; begin_schedule; }
job_stop() { verify_registration "$PLIST"; halt; }
job_trigger() { verify_registration "$PLIST"; trigger; }
job_status() {
	if loaded; then show_job; fi
	[ ! -f "$JOB_LOG" ] || { echo "the last lines of $JOB_LOG:"; tail -n 5 "$JOB_LOG"; }
}
job_logs() {
	[ -f "$JOB_LOG" ] || { echo 'no log yet' >&2; return 0; }
	tail -n "$LINES" ${FOLLOW:+-F} "$JOB_LOG"
}
{{end}}`

const ctlDarwin = `#!/bin/sh
# ctl for {{.M.Node}}/{{.M.Instance}} ({{.M.Service}}), written by {{.Writer}}.
#
{{if .Schedule}}#   ./ctl install      put the program in place and start its schedule{{if .Manual}} once ./ctl start says so{{end}}
#   ./ctl start | stop     resume the schedule, or pause it until start
#   ./ctl trigger      run once now, through the service manager
{{else}}#   ./ctl install      put the program in place{{if .Manual}}; ./ctl start runs it{{else}} and start it, now and at every login{{end}}
#   ./ctl start | stop     run it, or keep it stopped until start
{{end}}#   ./ctl uninstall    stop, unregister, unlink; --purge also deletes {{.RuntimeDir}}/var/
#   ./ctl restart | status | logs [-f] [-n lines]
#   ./ctl link | unlink    put the bundle's commands on $PATH, or take them off
#   ./ctl run          run in the foreground, for debugging
{{if .BinModule}}#   ./ctl bin          show, download or roll back the program
{{end}}#   --yes, or -y, after a command approves what it would ask about, for scripts
#
# The bundle may be unpacked anywhere. With a dir in its manifest, install
# copies it there and keeps {{.RuntimeDir}}/var/; without, it stays where it is.
set -eu

OWN_ARGUMENTS='{{if .BinModule}}bin{{end}}'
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
{{template "plist_names" .}}
# The program comes from its {{.Source}} source; BIN is its directory.
BIN={{.BinDir}}
# requires fails install when a program the bundle runs with is missing.
{{template "requires" .}}
{{template "install_binary" .}}
{{template "prepare_binary" .}}{{if .AssetDigest}}
{{template "host_asset_preflight" .}}{{end}}
OWNER=$(id -un)
GROUP=$(id -gn)
{{template "self_signed" .}}
{{template "machine_tools" .}}DOMAIN="gui/$(id -u)"
SHIM_HOME=$HOME
SHIMS={{.Commands}}
EXPOSE="{{.Expose}}"
# A shim carries this line, which is how unlink and {{if eq .Tool "rhumb"}}rhumb deploy gc{{else}}gc{{end}} know it
# is this bundle's.
MARK="# {{.Tool}}-bundle: $DIR"

# notice tells what only the running program knows; it never fails ctl.
{{template "notice" .}}
{{template "command_line" .}}

xml() { sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g'; }

{{template "copy_in" .}}
{{template "environment" .}}

{{template "write_plist" .}}

{{if .Account}}{{template "account" .}}
check_account() {
	check_user
	[ "$OWNER" = {{.Owner}} ] || refuse_account "you are $OWNER, and launchd runs an agent as the user who installs it: run this as "{{.Owner}}
}
{{end}}# registered_path is the PATH the installed service has.
registered_path() {
	[ ! -f "$PLIST" ] || sed -n 's/^.*<key>PATH<\/key><string>\(.*\)<\/string>.*$/\1/p' "$PLIST" | sed -e 's/&lt;/</g' -e 's/&gt;/>/g' -e 's/&amp;/\&/g'
}
{{with .OpenFiles}}# check_open_files stops an install that asks for more than macOS gives a process.
check_open_files() {
	most=$(sysctl -n kern.maxfilesperproc)
	[ {{.}} -le "$most" ] || {
		echo "limits.open_files: this machine gives a process at most $most (kern.maxfilesperproc), and the instance asks for {{.}}. Nothing was changed." >&2
		exit 1
	}
}
{{end}}# registered says whether launchd has the instance labelled LABEL.
registered() { [ -e "$HOME/{{.AgentDir}}/$1.plist" ] || launchctl print "$DOMAIN/$1" >/dev/null 2>&1; }
{{template "job_state" .}}
show_logs() {
	set -- "$ROOT"/var/log/*.log
	[ -e "$1" ] || { echo 'no log yet' >&2; return 0; }
	tail -n "$LINES" ${FOLLOW:+-F} "$@"
}
{{template "run" .}}
{{template "job_runs" .}}
{{- if .Launch}}

# launch_with_hooks is what launchd runs: the start hook, the program and the stop
# hook after it.
launch_with_hooks() {
{{- if .HookStart}}
	(run_hook start)
{{- end}}
{{- if not .HookStop}}
	launch
{{- else}}
	service_environment
	set -- {{.Args}}
	# The program is a child, so that something is left to run the hook. It gets
	# the signals sent here, and a signal ends the wait for it too soon.
	"$@" &
	child=$!
	for signal in TERM INT HUP; do trap "kill -$signal $child 2>/dev/null || :" "$signal"; done
	while :; do
		code=0
		wait "$child" || code=$?
		kill -0 "$child" 2>/dev/null || break
	done
	trap '' TERM INT HUP
	(run_hook stop) || :
	exit "$code"
{{- end}}
}
{{- end}}

{{template "link" .}}

{{template "unlink_shims" .}}

check_home
case "${1:-}" in
install)
	{{if .Account}}check_account; {{end}}{{if .OpenFiles}}check_open_files; {{end}}{{if .MachineTools}}check_tools; {{end}}requires; confirm_storage "$DIR" '' "$ACCEPT" install; check_files; {{if .AssetDigest}}host_asset_preflight; {{end}}plan_plist
{{- if not .Manual}}
	echo "{{if .Schedule}}SCHEDULE $LABEL, {{.ScheduleText}}, now and at every login{{else}}START $LABEL now and at every login{{end}}" >&2
{{- end}}
	if loaded; then check_loaded; fi
{{- if .Schedule}}
	check_idle
	was=$(loaded && echo 1 || :)
{{- else}}
	was=$(is_running && echo 1 || :)
{{- end}}
	approve_changes
	prepare_binary; {{if .Schedule}}pause_schedule; {{end}}stage_binary; copy_in; publish_binary; self_signed
{{- if not .Schedule}}
	# Everything is in place, so what ran is down only for the change itself.
	unload
{{- end}}
	write_plist
	guard_restore "$FORMER"
{{- if .Manual}}
	if [ -n "$was" ]; then begin; else echo 'installed; ./ctl start {{if .Schedule}}starts its schedule{{else}}runs it{{end}}'; fi
{{- else}}
	begin
{{- end}}
	say_status
	[ -z "$EXPOSE" ] || echo "commands are in $BIN; ./ctl link puts them on \$PATH"
	if loaded; then notice; fi
	;;
uninstall)
	[ ! -L "$ROOT" ] || fail_file "$ROOT"
	plan_restore "$AGENT"
	plan_restore "$SESSION"
	plan_unlink_shims
	[ -z "$PURGE" ] || plan_purge
	approve_changes
	remove_plists
	unlink_shims
	if [ -n "$PURGE" ]; then purge_runtime; fi
	;;
{{if .Schedule}}start | restart) check_installed; begin_schedule; notice ;;
trigger) check_installed; trigger ;;
{{else}}start)
	check_installed
	# launchd goes on knowing a program that ended, and does not start it again.
	if is_running; then
		check_loaded
		launchctl enable "$DOMAIN/$LABEL"
		watch_start
	else
		unload
		begin
	fi
	notice
	;;
restart) check_installed; unload; begin; notice ;;
{{end}}stop) check_installed; halt ;;
status)
	say_status
	if loaded; then
		show_job
		notice
	fi
	;;
logs) log_options "$@"; show_logs ;;
link) link ;;
unlink) plan_unlink_shims; approve_changes; unlink_shims ;;
{{if .BinModule}}bin) shift; bin_main "$@" ;;
{{end}}run)
{{if .OpenFiles}}	echo "The limits do not apply to a run in the foreground." >&2
{{end}}	launch ;;
{{if .Launch}}launch) launch_with_hooks ;;
{{end}}*) print_help >&2; exit 2 ;;
esac
`

// machine asks the hardware: uname answers for the shell, which on Apple
// silicon may itself be translated. Such a Mac runs amd64 programs only through
// Rosetta, which it may not have, so ctl runs one.
func (launchdManager) machine(arch string) machineCheck {
	const appleSilicon = `[ "$(sysctl -n hw.optional.arm64 2>/dev/null)" = 1 ]`
	if arch == "amd64" {
		return machineCheck{Runs: "x86_64", Command: "if ! " + appleSilicon + "; then uname -m; elif arch -x86_64 /usr/bin/true 2>/dev/null; then echo x86_64; else echo 'arm64 without Rosetta'; fi"}
	}
	return machineCheck{Runs: arch, Command: "if " + appleSilicon + "; then echo arm64; else uname -m; fi"}
}

func (launchdManager) searched(s Scan) string { return filepath.Join(s.Home, agentDir) }

// leftovers finds login agents under the prefix whose bundle is gone.
func (m launchdManager) leftovers(s Scan) ([]Leftover, error) {
	bundleKey := regexp.MustCompile(`<key>` + regexp.QuoteMeta(toolBundleKey(s.Tool)) + `</key><string>([^<]*)</string>`)
	var out []Leftover
	var problems []error
	plists, _ := filepath.Glob(filepath.Join(m.searched(s), s.LabelPrefix+".*.plist"))
	for _, p := range plists {
		file, err := openEntry(p)
		if file == nil {
			problems = append(problems, err)
			continue
		}
		data, err := io.ReadAll(file)
		problems = append(problems, err, file.Close())
		found := bundleKey.FindSubmatch(data)
		if found == nil {
			continue
		}
		bundle := unescapeXML(string(found[1]))
		if gone(bundle) {
			out = append(out, Leftover{Kind: platform.Launchd, Path: p, Label: strings.TrimSuffix(filepath.Base(p), ".plist"), Bundle: bundle})
		}
	}
	return out, errors.Join(problems...)
}

// unregister boots out an agent that is still loaded.
func (launchdManager) unregister(l Leftover) error {
	domain := "gui/" + strconv.Itoa(os.Getuid()) + "/" + l.Label
	if exec.Command("launchctl", "print", domain).Run() != nil {
		return nil
	}
	if out, err := exec.Command("launchctl", "bootout", domain).CombinedOutput(); err != nil {
		return errors.New(strings.TrimSpace(string(out)))
	}
	return nil
}

func unescapeXML(s string) string {
	return strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&").Replace(s)
}

func (launchdManager) registrations(m bundle.Manifest, label string) []string {
	entry := "Register login agent: ~/" + agentDir + "/" + label + ".plist"
	if m.Manual() {
		entry = "Register launchd plist beside ctl: " + label + ".plist"
	}
	plan := []string{entry, startPlan(m, "login")}
	if m.Host != nil && m.Dir == "" {
		plan = append(plan, "Runs from where the bundle is unpacked: its node writes no dirs.host")
	}
	if m.Host != nil && slices.Contains(m.Capabilities, lowPorts) {
		plan = append(plan, "Listens below 1024 only on all addresses together: macOS keeps those ports of a single address for root")
	}
	if m.Host != nil && !slices.Contains(m.Capabilities, lowPorts) && (m.Drop.All() || slices.Contains(m.Drop, lowPorts)) {
		plan = append(plan, "Can still listen below 1024 on all addresses together: macOS takes that from no program, whatever drop_capabilities says")
	}
	return plan
}
