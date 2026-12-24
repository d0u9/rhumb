package deploy

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"text/template"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/hostprogram"
	"github.com/d0u9/rhumb/internal/limits"
	"github.com/d0u9/rhumb/internal/platform"
	"github.com/d0u9/rhumb/internal/runmode"
)

const agentDir = "Library/LaunchAgents"

type launchdManager struct{}

func (launchdManager) name(hostprogram.Service) string { return platform.Launchd }

func (launchdManager) present() string { return "command -v launchctl >/dev/null 2>&1" }

// check refuses what a launchd agent cannot carry, in the order Build has
// always checked it.
func (launchdManager) check(m bundle.Manifest, svc hostprogram.Service, platform string) error {
	if m.Start == runmode.StartBoot {
		return errors.New("start: boot is not supported by launchd bundles: they belong to a user, whose login starts them; write login or manual")
	}
	if len(svc.Capabilities) > 0 {
		return fmt.Errorf("capabilities are Linux's; %s has none to give", platform)
	}
	if len(svc.Packages) != 0 {
		return errors.New("packages are not supported by launchd bundles")
	}
	if svc.Schedule != "" {
		return fmt.Errorf("schedule is run by a systemd timer; %s has none", platform)
	}
	// Its own limits are per process or per user, and one on memory only
	// says whose to take first: none holds for a whole program.
	if finite := m.Limits.Finite(); len(finite) > 0 {
		return fmt.Errorf("limits %s: launchd cannot limit a program with the processes it starts; remove them, or write %s for this one",
			strings.Join(finite, ", "), limits.Unlimited)
	}
	return nil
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

// defaultDir keeps the bundle where it was unpacked.
func (launchdManager) defaultDir(bundle.Manifest, string) string { return `"$HERE"` }
func (launchdManager) ctl(h hostCtl) ([]byte, error) {
	h["AgentDir"] = agentDir
	// A little longer than launchd gives the program before it kills it.
	h["StopTenths"] = 10 * (h["StopSeconds"].(int) + 5)
	h["KeepAlive"] = launchdKeepAlive[h["Restart"].(string)]
	// launchd has no environment file and no hook of its own: ctl launch does
	// both around the program.
	h["Launch"] = h["EnvFiles"] != "" || h["HookStart"] != "" || h["HookStop"] != ""
	h["FileMeta"] = "stat -f '%u:%g:%Lp'"
	return executeHost(launchdCtl, h)
}

var launchdCtl = template.Must(template.Must(template.New("ctl").Parse(hostShell)).Parse(ctlDarwin))

const ctlDarwin = `#!/bin/sh
# ctl for {{.M.Node}}/{{.M.Instance}} ({{.M.Service}}), written by {{.Writer}}.
#
#   ./ctl install      put the program in place{{if .Manual}}; ./ctl start runs it{{else}} and start it, now and at every login{{end}}
#   ./ctl uninstall    stop, unregister, unlink; --purge also deletes {{.RuntimeDir}}/var/
#   ./ctl start | stop     run it, or keep it stopped until start
#   ./ctl restart | status | logs [-f] [-n lines]
#   ./ctl link | unlink    put the bundle's commands on $PATH, or take them off
#   ./ctl run          run in the foreground, for debugging
{{if .BinModule}}#   ./ctl bin          show, download or roll back the program
{{end}}#   --yes, or -y, after a command approves what it would ask about, for scripts
#
# The bundle may be unpacked anywhere. With a dir in its manifest, install
# copies it there and keeps {{.RuntimeDir}}/var/; without, it stays where it is.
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
# A plist in LaunchAgents is loaded at every login. One beside ctl is loaded by
# ctl alone. PLIST is the one install writes, and FORMER the one it did when the
# service started the other way.
AGENT="$HOME/{{.AgentDir}}/$LABEL.plist"
SESSION="$DIR/$LABEL.plist"
{{- if .Manual}}
PLIST=$SESSION FORMER=$AGENT
{{- else}}
PLIST=$AGENT FORMER=$SESSION
{{- end}}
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

{{template "copy_in" .}}
{{template "environment" .}}

# launchd opens these logs itself. Reject links before stopping a service
# or changing any plist.
plan_plist() {
	for path in "$ROOT" "$ROOT/var" "$ROOT/var/log"; do
		[ ! -L "$path" ] && { [ ! -e "$path" ] || [ -d "$path" ]; } || fail_file "$path"
	done
	for path in "$ROOT/var/log/out.log" "$ROOT/var/log/err.log"; do
		[ ! -L "$path" ] && { [ ! -e "$path" ] || [ -f "$path" ]; } || fail_file "$path"
	done
	plan_write "$PLIST" 0644 current
	plan_restore "$FORMER"
}

# in_use is the plist launchd loaded this program from.
in_use() { if has_record "$FORMER"; then echo "$FORMER"; else echo "$PLIST"; fi; }

write_plist() {
	mkdir -p "$ROOT/var/log" "${PLIST%/*}"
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
		{{if .Launch}}printf '%s\n' /bin/sh "$DIR/ctl" launch{{else}}command_line{{end}} | while IFS= read -r a; do
			printf '\t\t<string>%s</string>\n' "$(printf %s "$a" | xml)"
		done
		cat <<EOF
	</array>
	<key>WorkingDirectory</key><string>$(printf %s "$ROOT/var" | xml)</string>
	<key>EnvironmentVariables</key>
	<dict>
		<key>PATH</key><string>$(printf %s "$SERVICE_PATH" | xml)</string>
{{range $key, $dir := .RuntimeEnv}}		<key>{{$key}}</key><string>$(printf %s "$ROOT/{{$dir}}" | xml)</string>
{{end}}	</dict>
	<key>RunAtLoad</key><true/>
	<key>KeepAlive</key>{{.KeepAlive}}
	<key>ExitTimeOut</key><integer>{{.StopSeconds}}</integer>
	<key>StandardOutPath</key><string>$(printf %s "$ROOT/var/log/out.log" | xml)</string>
	<key>StandardErrorPath</key><string>$(printf %s "$ROOT/var/log/err.log" | xml)</string>
</dict>
</plist>
EOF
	)
	printf '%s\n' "$content" | guard_write "$PLIST" 0644 current
}

# registered_path is the PATH the installed service has.
registered_path() {
	[ ! -f "$PLIST" ] || sed -n 's/^.*<key>PATH<\/key><string>\(.*\)<\/string>.*$/\1/p' "$PLIST" | sed -e 's/&lt;/</g' -e 's/&gt;/>/g' -e 's/&amp;/\&/g'
}
# registered says whether launchd has the instance labelled LABEL.
registered() { [ -e "$HOME/{{.AgentDir}}/$1.plist" ] || launchctl print "$DOMAIN/$1" >/dev/null 2>&1; }
loaded() { launchctl print "$DOMAIN/$LABEL" >/dev/null 2>&1; }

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
}
show_logs() {
	set -- "$ROOT"/var/log/*.log
	[ -e "$1" ] || { echo 'no log yet' >&2; return 0; }
	tail -n "$LINES" ${FOLLOW:+-F} "$@"
}
{{template "run" .}}
# begin loads the plist, which starts the program.
begin() {
	launchctl enable "$DOMAIN/$LABEL"
	launchctl bootstrap "$DOMAIN" "$PLIST"
	watch_start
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
	! loaded || { echo "launchd still runs $LABEL {{.StopSeconds}} seconds after it was asked to stop it" >&2; exit 1; }
}
check_installed() {
	[ -f "$PLIST" ] || { echo 'not installed; run ./ctl install' >&2; exit 1; }
	verify_registration "$PLIST"
}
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
	requires; confirm_storage "$DIR" '' "$ACCEPT" install; check_files; {{if .AssetDigest}}host_asset_preflight; {{end}}plan_plist
{{- if not .Manual}}
	echo "START $LABEL now and at every login" >&2
{{- end}}
	if loaded; then check_loaded; fi
	was=$(is_running && echo 1 || :)
	approve_changes
	prepare_binary; stage_binary; copy_in; publish_binary; self_signed
	# Everything is in place, so what ran is down only for the change itself.
	unload
	write_plist
	guard_restore "$FORMER"
{{- if .Manual}}
	if [ -n "$was" ]; then begin; else echo 'installed; ./ctl start runs it'; fi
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
	unload
	# Another service of this label is not to be born stopped.
	if stopped; then launchctl enable "$DOMAIN/$LABEL"; fi
	guard_restore "$AGENT"
	guard_restore "$SESSION"
	unlink_shims
	if [ -n "$PURGE" ]; then purge_runtime; fi
	;;
start)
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
stop)
	check_installed
{{- if not .Manual}}
	launchctl disable "$DOMAIN/$LABEL"
{{- end}}
	unload
	;;
restart) check_installed; unload; begin; notice ;;
status)
	say_status
	if loaded; then
		launchctl print "$DOMAIN/$LABEL" | grep -E "^$(printf '\t')(state|pid|last exit code) =" | sed 's/^[[:space:]]*//'
		notice
	fi
	;;
logs) log_options "$@"; show_logs ;;
link) link ;;
unlink) plan_unlink_shims; approve_changes; unlink_shims ;;
{{if .BinModule}}bin) shift; bin_main "$@" ;;
{{end}}run)
	launch ;;
{{if .Launch}}launch) launch_with_hooks ;;
{{end}}*) sed -n '2p; 3,/^#$/p' "$0" | sed 's/^# \{0,1\}//' >&2; exit 2 ;;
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

func (launchdManager) registrations(m bundle.Manifest, _ hostprogram.Service, label string) []string {
	if m.Manual() {
		return []string{"Register launchd plist beside ctl: " + label + ".plist", "Starts only by ctl start"}
	}
	return []string{"Register login agent: ~/" + agentDir + "/" + label + ".plist", "Starts now and at every login"}
}
