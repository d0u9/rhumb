package deploy

import (
	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/runmode"
)

// restartOf is what happens to a program that ended: with a schedule nothing
// does until its next time.
func restartOf(m bundle.Manifest) string {
	if m.Schedule != nil {
		return runmode.RestartNever
	}
	return m.RestartOr()
}

// scheduleText is what ctl says of m's schedule, or empty.
func scheduleText(m bundle.Manifest) string {
	if m.Schedule == nil {
		return ""
	}
	return m.Schedule.String()
}

// startPlan is the line of a plan that says when what install registers starts
// the program on its own. at is what the manager starts its programs at.
func startPlan(m bundle.Manifest, at string) string {
	switch {
	case m.Schedule != nil && m.Manual():
		return "Runs " + m.Schedule.String() + ", once ctl start says so"
	case m.Schedule != nil:
		return "Runs " + m.Schedule.String() + ", from now and after every " + at
	case m.Manual():
		return "Starts only by ctl start"
	}
	return "Starts now and at every " + at
}

// settleSeconds is how long ctl watches a program it has just started. One with
// a wrong configuration ends within it, and a person still waits for the answer.
const settleSeconds = 5

// runStateShell is what every ctl says and checks about a program that runs, however
// it is run. Each adapter gives it three functions:
//
//	run_state   prints "running" and a word that is another after each start of
//	            the program, "restarting", "ended" and the exit code, or "absent"
//	run_when    prints when it starts on its own
//	show_logs   prints the last $LINES lines, and goes on when $FOLLOW is set
//
// and for one with a schedule, whose run_state is that of its last run, also
//
//	schedule_on succeeds while its times start it
const runStateShell = `{{define "run"}}# say_status prints the first line of status, which reads the same however the
# program is run. What follows it is the manager's own.
{{- if .Schedule}}
say_status() {
	set -- $(run_state)
	[ "${1:-absent}" != absent ] || { echo 'not installed'; return 0; }
	if schedule_on; then now=on; else now=paused; fi
	echo "schedule $now, {{.ScheduleText}}; $(run_when)"
	case $1 in
	running | restarting) echo 'a run is in progress' ;;
	ended) [ "${2:-0}" = 0 ] || echo "the last run failed with exit code $2" ;;
	esac
}
{{- else}}
say_status() {
	set -- $(run_state)
	case ${1:-absent} in
	running) now=running ;;
	restarting) now='restarting after it ended' ;;
	ended) now=stopped; [ "${2:-0}" = 0 ] || now="stopped, last exit code $2" ;;
	*) echo 'not installed'; return 0 ;;
	esac
	echo "$now; $(run_when)"
}
{{- end}}
# is_running also says yes for a program that is about to be started again.
is_running() { case "$(run_state)" in running* | restarting) ;; *) return 1 ;; esac; }
{{- if not .Schedule}}
# watch_start fails when the program just started does not stay up, and shows
# its last lines. What is installed stays.
watch_start() {
	first= seconds=0
	while [ "$seconds" -lt {{.Settle}} ]; do
		sleep 1
		seconds=$((seconds + 1))
		set -- $(run_state)
		case ${1:-absent} in
		running)
			[ -n "$first" ] || first=${2:-0}
			[ "${2:-0}" != "$first" ] || continue
			;;
{{- if ne .Restart "always"}}
		ended)
			if [ "${2:-0}" = 0 ]; then
				echo 'the program ended without an error, and is not started again'
				return 0
			fi
			;;
{{- end}}
		esac
		echo 'the program does not stay up. Its last lines:' >&2
		FOLLOW= LINES=20
		show_logs >&2 || true
		exit 1
	done
}
{{- end}}
# log_options reads what follows logs: -f goes on as lines are written, and -n
# says how many of the last ones to begin with.
log_options() {
	FOLLOW= LINES=100
	shift
	while [ $# -gt 0 ]; do
		case $1 in
		-f) FOLLOW=yes ;;
		-n) LINES=${2:-}; [ $# -lt 2 ] || shift ;;
		*) LINES= ;;
		esac
		shift
	done
	case $LINES in '' | *[!0-9]*) echo 'usage: ./ctl logs [-f] [-n lines]' >&2; exit 2 ;; esac
}{{end}}`

// removedShell answers a command that has another name now. It stands before
// anything is asked of the machine.
const removedShell = `replaced() { echo "ctl $1 is no longer a command: $2" >&2; exit 2; }
case ${1:-} in
up) replaced up 'use ./ctl start' ;;
down) replaced down 'use ./ctl stop, or ./ctl uninstall' ;;
reload) replaced reload 'use ./ctl restart' ;;
enable | disable) replaced "$1" "start in the service's deploy.yaml says when it starts on its own; ./ctl stop keeps it stopped until ./ctl start" ;;
esac
`
