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
)

const agentDir = "Library/LaunchAgents"

type launchdManager struct{}

func (launchdManager) name(hostprogram.Service) string { return platform.Launchd }

func (launchdManager) present() string { return "command -v launchctl >/dev/null 2>&1" }

// check refuses what a launchd agent cannot carry, in the order Build has
// always checked it.
func (launchdManager) check(m bundle.Manifest, svc hostprogram.Service, platform string) error {
	if len(svc.EnvFiles) > 0 {
		return errors.New("env_files is not supported by launchd bundles yet")
	}
	if len(svc.Hooks.Start) > 0 || len(svc.Hooks.Stop) > 0 {
		return fmt.Errorf("hooks are run by systemd; %s has none", platform)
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

// defaultDir keeps the bundle where it was unpacked.
func (launchdManager) defaultDir(bundle.Manifest, string) string { return `"$HERE"` }
func (launchdManager) ctl(h hostCtl) ([]byte, error) {
	h["AgentDir"] = agentDir
	h["FileMeta"] = "stat -f '%u:%g:%Lp'"
	return executeHost(launchdCtl, h)
}

var launchdCtl = template.Must(template.Must(template.New("ctl").Parse(hostShell)).Parse(ctlDarwin))

const ctlDarwin = `#!/bin/sh
# ctl for {{.M.Node}}/{{.M.Instance}} ({{.M.Service}}), written by {{.Writer}}.
#
#   ./ctl install      put the program in place; nothing starts
#   ./ctl start | stop     run under launchd until stopped or logged out
#   ./ctl enable | disable start at every login, or no longer
#   ./ctl uninstall    stop, disable, unlink; --purge also deletes {{.RuntimeDir}}/var/
#   ./ctl reload | status | logs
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
ROOT="$DIR/{{.RuntimeDir}}"
INPUT="$HERE/{{.RuntimeDir}}"
{{.Storage}}
LABEL={{.Label}}
# Enabled, the plist is in LaunchAgents and launchd loads it at login;
# started only, it is beside ctl and nothing loads it again.
AGENT="$HOME/{{.AgentDir}}/$LABEL.plist"
SESSION="$DIR/$LABEL.plist"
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

enabled() { has_record "$AGENT"; }

# launchd opens these logs itself. Reject links before stopping a service
# or changing any plist.
plan_plist() {
	for path in "$ROOT" "$ROOT/var" "$ROOT/var/log"; do
		[ ! -L "$path" ] && { [ ! -e "$path" ] || [ -d "$path" ]; } || fail_file "$path"
	done
	for path in "$ROOT/var/log/out.log" "$ROOT/var/log/err.log"; do
		[ ! -L "$path" ] && { [ ! -e "$path" ] || [ -f "$path" ]; } || fail_file "$path"
	done
	plan_write "$1" 0644 current
}

# plist is the file launchd loads this program from.
plist() { if enabled; then echo "$AGENT"; else echo "$SESSION"; fi; }

write_plist() {
	PLIST=$1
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
		command_line | while IFS= read -r a; do
			printf '\t\t<string>%s</string>\n' "$(printf %s "$a" | xml)"
		done
		cat <<EOF
	</array>
	<key>WorkingDirectory</key><string>$(printf %s "$ROOT/var" | xml)</string>
	<key>EnvironmentVariables</key>
	<dict>
		<key>PATH</key><string>$(printf %s "{{.RuntimePath}}" | xml)</string>
{{range $key, $dir := .RuntimeEnv}}		<key>{{$key}}</key><string>$(printf %s "$ROOT/{{$dir}}" | xml)</string>
{{end}}	</dict>
	<key>RunAtLoad</key><true/>
	<key>KeepAlive</key><true/>
	<key>StandardOutPath</key><string>$(printf %s "$ROOT/var/log/out.log" | xml)</string>
	<key>StandardErrorPath</key><string>$(printf %s "$ROOT/var/log/err.log" | xml)</string>
</dict>
</plist>
EOF
	)
	printf '%s\n' "$content" | guard_write "$PLIST" 0644 current
}

# registered says whether launchd has the instance labelled LABEL.
registered() { [ -e "$HOME/{{.AgentDir}}/$1.plist" ] || launchctl print "$DOMAIN/$1" >/dev/null 2>&1; }
loaded() { launchctl print "$DOMAIN/$LABEL" >/dev/null 2>&1; }

start() {
	[ -f "$DIR/ctl" ] || { echo "not installed; run ./ctl install" >&2; exit 1; }
	if loaded; then
		check_loaded
		[ "$1" = reload ] || return 0
	fi
	selected=$(plist)
	plan_plist "$selected"
	approve_changes
	if [ "$1" = reload ]; then stop; fi
	write_plist "$selected"
	launchctl bootstrap "$DOMAIN" "$selected"
}

# A matching launchd label alone does not establish ownership.
check_loaded() {
	verify_registration "$(plist)"
}

# bootout returns before the service is gone. Wait for it: a start right after
# would still see it loaded and do nothing, and reload would leave it stopped.
stop() {
	loaded || return 0
	check_loaded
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

check_home
case "${1:-}" in
install)
	requires; confirm_storage "$DIR" '' "$ACCEPT" install; check_files; {{if .AssetDigest}}host_asset_preflight; {{end}}prepare_binary; stage_binary; copy_in; publish_binary; self_signed
	if loaded; then
		echo "installed; the service still runs as before, ./ctl reload restarts it with this"
	else
		echo "installed; ./ctl start runs it now, ./ctl enable at every login"
	fi
	[ -z "$EXPOSE" ] || echo "commands are in $BIN; ./ctl link puts them on \$PATH"
	;;
uninstall)
	[ ! -L "$ROOT" ] || fail_file "$ROOT"
	plan_restore "$AGENT"
	plan_restore "$SESSION"
	plan_unlink_shims
	[ -z "$PURGE" ] || plan_purge
	approve_changes
	stop
	guard_restore "$AGENT"
	guard_restore "$SESSION"
	unlink_shims
	if [ -n "$PURGE" ]; then purge_runtime; fi
	;;
start) start start; notice ;;
stop) stop ;;
enable)
	was=$(loaded && echo 1 || true)
	plan_plist "$AGENT"
	plan_restore "$SESSION"
	approve_changes
	stop
	write_plist "$AGENT"
	guard_restore "$SESSION"
	# Enabling does not start what was stopped.
	[ -z "$was" ] || launchctl bootstrap "$DOMAIN" "$AGENT"
	echo "starts at every login; ./ctl start runs it now"
	;;
disable)
	was=$(loaded && echo 1 || true)
	plan_restore "$AGENT"
	if [ -n "$was" ]; then plan_plist "$SESSION"; fi
	approve_changes
	stop
	guard_restore "$AGENT"
	if [ -n "$was" ]; then
		write_plist "$SESSION"
		launchctl bootstrap "$DOMAIN" "$SESSION"
	fi
	echo "no longer starts at login"
	;;
reload) if loaded; then start reload; fi ;;
status) status; if loaded; then notice; fi ;;
logs) tail -n 100 "$ROOT"/var/log/*.log ;;
link) link ;;
unlink) plan_unlink_shims; approve_changes; unlink_shims ;;
{{if .BinModule}}bin) shift; bin_main "$@" ;;
{{end}}run)
{{range $key, $dir := .RuntimeEnv}}	export {{$key}}="$ROOT/{{$dir}}"
{{end}}	mkdir -p "$ROOT/var"; cd "$ROOT/var"; export PATH="{{.RuntimePath}}"
	set -- {{.Args}}; exec "$@" ;;
*) sed -n '2p; 3,/^#$/p' "$0" | sed 's/^# \{0,1\}//' >&2; exit 2 ;;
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

func (launchdManager) registrations(_ hostprogram.Service, label string) []string {
	return []string{"Optional login agent: ~/" + agentDir + "/" + label + ".plist"}
}
