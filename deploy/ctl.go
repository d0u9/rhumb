package deploy

// ctlDarwin is the ctl of a bundle for macOS. install only puts the program
// in place; start runs it under launchd for this login, and enable makes it
// a LaunchAgent that starts at every login. launchd restarts it when it
// exits.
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
requires() {
	for p in {{.Requires}}; do
		command -v "$p" >/dev/null 2>&1 || { echo "this bundle needs $p on \$PATH; install it and run ./ctl install again" >&2; exit 1; }
	done
}
install_binary() {
	{{.InstallBinary}}
}
OWNER=$(id -un)
GROUP=$(id -gn)
self_signed() {
	{{.SelfSigned}}
}
DOMAIN="gui/$(id -u)"
SHIMS="$HOME/.local/bin"
EXPOSE="{{.Expose}}"
# A shim carries this line, which is how unlink and {{if eq .Tool "rhumb"}}rhumb deploy gc{{else}}gc{{end}} know it
# is this bundle's.
MARK="# {{.Tool}}-bundle: $DIR"

# notice tells what only the running program knows; it never fails ctl.
notice() {
	set -- {{.Notice}}
	[ $# -gt 0 ] && [ -x "$1" ] || return 0
	"$@" || true
}
command_line() { set -- {{.Args}}; for a; do printf '%s\n' "$a"; done; }

xml() { sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g'; }

copy_in() {
	[ "$HERE" != "$DIR" ] || return 0
	mkdir -p "$DIR"
	rm -rf "$DIR/bin" "$DIR/conf"
	for f in ctl manifest.yaml bin conf; do
		[ ! -e "$HERE/$f" ] || cp -R "$HERE/$f" "$DIR/$f"
	done
	mkdir -p "$DIR/bin"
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

link() {
	mkdir -p "$SHIMS"
	for name in $EXPOSE; do
		shim="$SHIMS/$name"
		if [ -e "$shim" ] && ! grep -qxF "$MARK" "$shim"; then
			echo "$shim exists and is not this bundle's; not replacing it" >&2
			exit 1
		fi
		printf '#!/bin/sh\n%s\nexec "%s/%s" "$@"\n' "$MARK" "$BIN" "$name" >"$shim"
		chmod 755 "$shim"
	done
}

unlink_shims() {
	for name in $EXPOSE; do
		shim="$SHIMS/$name"
		if [ -f "$shim" ] && grep -qxF "$MARK" "$shim"; then rm -f "$shim"; fi
	done
}

case "${1:-}" in
install)
	requires; copy_in; install_binary; self_signed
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
*) sed -n '2,14p' "$0" | sed 's/^# \{0,1\}//' >&2; exit 2 ;;
esac
`

// ctlDocker is the ctl of a containerised instance's bundle. install puts
// the files into the container's directory and starts it; the bundle itself
// is only what carried them there.
const ctlDocker = `#!/bin/sh
# ctl for {{.M.Node}}/{{.M.Instance}} ({{.M.Service}}), written by {{.Writer}}.
#
#   ./ctl install      create networks and directories, install files, start
#   ./ctl up | down | status | logs
{{- if .C.Check}}
#   ./ctl check        run the check against this bundle's files; change nothing
{{- end}}
{{- if .C.Setup}}
#   ./ctl setup [ARGS]  run the setup script again, with ARGS
{{- end}}
{{- if .Owners}}
#
# install runs as root, through sudo when needed: some mounts belong to the
# program's user in the container. What it writes elsewhere stays the
# invoking user's.
{{- end}}
#   ./ctl uninstall    stop and remove the container; {{.C.Dir}} is kept
#
# A replaced or removed file of {{.C.Dir}} is kept in its .{{.Tool}}-backup/.
# install prints each output it changed or removed{{if .C.Setup}}; setup reads
# them, one per line, from the file CHANGED names{{end}}.
# COMPOSE overrides the compose command, docker compose by default.
set -eu

HERE=$(cd "$(dirname "$0")" && pwd -P)
LABEL={{.Label}}
DIR={{q .C.Dir}}
COMPOSE=${COMPOSE:-docker compose}
compose() { $COMPOSE --project-directory "$DIR" -f "$DIR/compose.yaml" "$@"; }

# A container network is created with its range; one already there is
# checked, never removed: other containers may be on it.
networks() {
{{- range .M.Networks}}
	if ! docker network inspect {{q .Name}} >/dev/null 2>&1; then
		docker network create --subnet {{q .Subnet}}{{with .Gateway}} --gateway {{q .}}{{end}} {{q .Name}} >/dev/null
	elif ! docker network inspect {{q .Name}} | grep -q '"Subnet": "{{.Subnet}}"'; then
		echo "docker network {{.Name}} exists without subnet {{.Subnet}}: stop its containers, remove it, then run again" >&2
		exit 1
	fi
{{- end}}
	:
}

# give PATH hands what an install run through sudo wrote in the instance's
# directory back to the user who ran it. Anything outside that directory
# keeps the owner root gives it: a machine directory is not the user's.
give() {
	[ -n "${SUDO_UID:-}" ] || return 0
	case $1 in "$DIR" | "$DIR"/*) chown -h "$SUDO_UID:${SUDO_GID:-$SUDO_UID}" "$1" ;; esac
}

# give_dirs DIR gives DIR and every directory above it inside the
# instance's directory.
give_dirs() {
	case $1 in "$DIR"/*) ;; *) return 0 ;; esac
	d=$1
	while [ "$d" != "$DIR" ] && [ "$d" != / ] && [ "$d" != . ]; do
		give "$d"
		d=$(dirname "$d")
	done
}

# CHANGED_LIST holds, one per line, the output paths install changed or
# removed since setup last succeeded; setup reads it as CHANGED.
CHANGED_LIST="$DIR/.{{.Tool}}-changed"
# as_user runs env ARGS as the user who ran sudo, when install runs through
# it, so setup does what it did before install needed root, and what it
# writes stays that user's.
as_user() {
	if [ -n "${SUDO_UID:-}" ] && [ "$(id -u)" = 0 ]; then
		sudo -u "#$SUDO_UID" -g "#${SUDO_GID:-$SUDO_UID}" env "$@"
	else
		env "$@"
	fi
}
changed_env() { if [ -f "$CHANGED_LIST" ]; then echo "$CHANGED_LIST"; else echo /dev/null; fi; }

# backup FILE keeps a copy of FILE before it is replaced or removed: in
# BACKUP for a file of the instance's directory, where a program reading a
# whole mounted directory does not see it, and as FILE.bak elsewhere.
BACKUP="$DIR/.{{.Tool}}-backup"
backup() {
	case $1 in
	"$DIR"/*)
		b="$BACKUP/${1#"$DIR"/}"
		mkdir -p "$BACKUP" && chmod 700 "$BACKUP"
		give "$BACKUP"
		;;
	*) b="$1.bak" ;;
	esac
	mkdir -p "$(dirname "$b")"
	give_dirs "$(dirname "$b")"
	rm -rf -- "$b"
	cp -pRP -- "$1" "$b"
	give "$b"
}

# changed OUTPUT records that install changed or removed an output.
changed() {
{{- if .RestartOn}}
	case $1 in
	{{.RestartOn}})
		# Kept until the restart, if this install or its restart fails.
		touch "$DIR/.{{.Tool}}-restart-pending"
		give "$DIR/.{{.Tool}}-restart-pending"
		;;
	esac
{{- end}}
{{- if .C.Setup}}
	grep -qxF -- "$1" "$CHANGED_LIST" 2>/dev/null || printf '%s\n' "$1" >>"$CHANGED_LIST"
	give "$CHANGED_LIST"
{{- else}}
	:
{{- end}}
}

# place FILE TO MODE installs one file, keeping the replaced one when it
# differs.
place() {
	mkdir -p "$(dirname "$2")"
	give_dirs "$(dirname "$2")"
	if ! cmp -s "$HERE/files/$1" "$2"; then
		[ ! -f "$2" ] || backup "$2"
		echo "changed $1"
		changed "$1"
	fi
	install -m "$3" "$HERE/files/$1" "$2"
	give "$2"
}

# kept says whether this install places FILE.
kept() {
	case $1 in
	{{.Kept}}) return 0 ;;
	esac
	return 1
}

# PLACED lists every path the last successful install placed. A path on it
# that this install does not place is stale: forget_stale moves it out of
# the way as a replaced file is, and touches nothing ctl did not place.
PLACED="$DIR/.{{.Tool}}-placed"
forget_stale() {
	[ -f "$PLACED" ] || return 0
	while IFS= read -r p; do
		[ -n "$p" ] || continue
		kept "$p" && continue
		[ -e "$p" ] || [ -L "$p" ] || continue
		case $p in
		"$DIR"/*)
			backup "$p"
			rm -f -- "$p"
			echo "removed ${p#"$DIR"/}; a copy is in $BACKUP"
			changed "${p#"$DIR"/}"
			d=$(dirname "$p")
			while [ "$d" != "$DIR" ] && rmdir "$d" 2>/dev/null; do d=$(dirname "$d"); done
			;;
		*)
			mv -f -- "$p" "$p.bak"
			echo "removed $p; kept as $p.bak"
			;;
		esac
	done <"$PLACED"
}

# record_placed writes PLACED once every file is in place.
record_placed() {
	printf '%s\n' {{.KeptList}} >"$PLACED.tmp"
	chmod 600 "$PLACED.tmp"
	mv -f "$PLACED.tmp" "$PLACED"
	give "$PLACED"
}
{{- if .Prunes}}

# prune DIR removes from a read-only mounted directory every file install
# does not place there: one gone from the bundle, a stray, an old .bak. The
# directory holds what the bundle holds and nothing else.
prune() {
	[ -d "$1" ] || return 0
	find "$1" ! -type d | while IFS= read -r f; do
		kept "$f" && continue
		backup "$f"
		rm -f -- "$f"
		echo "removed ${f#"$DIR"/}; a copy is in $BACKUP"
		changed "${f#"$DIR"/}"
	done
	find "$1" -mindepth 1 -type d -empty -delete
}
{{- end}}

{{- if .C.Check}}
# STAGE is the bundle's files laid out as the instance's directory, for the
# check to read before install replaces anything.
STAGE="$DIR/.{{.Tool}}-next"
stage() {
	mkdir -p "$DIR"
	give "$DIR"
	rm -rf "$STAGE"
	mkdir -p "$STAGE" && chmod 700 "$STAGE"
{{- range .Staged}}
	mkdir -p "$(dirname "$STAGE/"{{q .Rel}})"
	install -m {{.Mode}} "$HERE/files/"{{q .From}} "$STAGE/"{{q .Rel}}
{{- end}}
{{- range .Owners}}
	chown -R {{q .Owner}} "$STAGE/"{{q .Rel}}
{{- end}}
}

# pending says whether install would change a file of the instance's
# directory: replace one, or remove one from a read-only mount or one the
# last install placed and this one does not.
pending() {
{{- range .Staged}}
	cmp -s "$HERE/files/"{{q .From}} "$DIR/"{{q .Rel}} || return 0
{{- end}}
{{- range .Prunes}}
	[ -z "$(find {{q .}} ! -type d 2>/dev/null | while IFS= read -r f; do kept "$f" || { echo x; break; }; done)" ] || return 0
{{- end}}
	[ ! -f "$PLACED" ] || [ -z "$(while IFS= read -r p; do [ -z "$p" ] || kept "$p" || { [ ! -e "$p" ] && [ ! -L "$p" ]; } || { echo x; break; }; done <"$PLACED")" ] || return 0
	return 1
}

# run_check runs the check against the staged files, in a throwaway
# container of the image that can write nothing and reach no network.
run_check() {
	stage
{{- if .VolumeKeys}}
	vols_before=$(compose_volumes)
{{- end}}
	echo 'checking the new files:' {{q .CheckLine}}
	ok=0
	$COMPOSE --project-directory "$DIR" -f "$HERE/compose.check.yaml" run --rm --no-deps -T check || ok=$?
	rm -rf "$STAGE"
{{- if .VolumeKeys}}
	forget_new_volumes "$vols_before"
{{- end}}
	if [ "$ok" != 0 ]; then
		echo "the check failed; nothing was installed" >&2
		exit 1
	fi
}
{{- if .VolumeKeys}}

# compose_volumes lists every volume compose created, on any project.
compose_volumes() { docker volume ls -q --filter label=com.docker.compose.volume; }

# forget_new_volumes BEFORE removes the instance's named volumes the check
# created, those not in BEFORE: up creates them as it would have.
forget_new_volumes() {
	for v in $(compose_volumes); do
		printf '%s\n' "$1" | grep -qxF -- "$v" && continue
		case $(docker volume inspect -f '{{"{{"}}index .Labels "com.docker.compose.volume"{{"}}"}}' "$v") in
		{{.VolumeKeys}}) docker volume rm "$v" >/dev/null ;;
		esac
	done
}
{{- end}}
{{- end}}

{{- if .Owners}}
# escalate runs ctl again through sudo, saying why first, unless it is
# root already: some mounts belong to the program's user in the container.
escalate() {
	[ "$(id -u)" != 0 ] || return 0
	{
		echo "$1 needs root: these mounts must be owned by the program's user in the container"
{{- range .Owners}}
		echo {{q .Line}}
{{- end}}
		echo "running: sudo $0 $*"
	} >&2
	command -v sudo >/dev/null 2>&1 || { echo "$1 needs root and sudo is not available; run $0 $1 as root" >&2; exit 1; }
	exec sudo env COMPOSE="$COMPOSE" "$0" "$@"
}
{{- end}}

install_files() {
	mkdir -p "$DIR"
	give "$DIR"
{{- range .Creates}}
	mkdir -p {{q .Dir}}
	give_dirs {{q .Dir}}
{{- if .Mode}}
	chmod {{.Mode}} {{q .Dir}}
{{- end}}
{{- end}}
{{- range .Places}}
	place {{q .From}} {{q .To}} {{.Mode}}
{{- end}}
{{- range .Prunes}}
	prune {{q .}}
{{- end}}
	forget_stale
	record_placed
{{- range .Owners}}
	chown -R {{q .Owner}} {{q .Source}}
{{- end}}
	install -m 0644 "$HERE/compose.yaml" "$DIR/compose.yaml"
	give "$DIR/compose.yaml"
}

case ${1:-} in
install)
{{- if .Owners}}
	escalate "$@"
{{- end}}
{{- if .C.Check}}
	if pending; then run_check; fi
{{- end}}
	networks
	install_files
{{- if .RestartOn}}
	# Only an absent container is guaranteed to read the files on first start.
	container=
	if [ -f "$DIR/.{{.Tool}}-restart-pending" ]; then
		container=$(compose ps -a -q {{q .C.Name}})
	fi
{{- end}}
{{- if not .C.OneShot}}
	compose up -d --remove-orphans
{{- end}}
{{- if .RestartOn}}
	if [ -n "$container" ]; then
		compose restart {{q .C.Name}}
	fi
	rm -f "$DIR/.{{.Tool}}-restart-pending"
{{- end}}
{{- if .Reload}}
	compose exec {{q .C.Name}} {{.Reload}}
{{- end}}
{{- with .C.Setup}}
	(cd "$DIR" && as_user CHANGED="$(changed_env)" {{with $.C.Name}}CONTAINER={{q .}} {{end}}sh ./{{q .}})
	rm -f "$CHANGED_LIST"
{{- end}}
{{- if .C.OneShot}}
	echo "installed into $DIR; nothing there runs until started"
{{- else}}
	echo "{{.C.Name}} started from $DIR"
{{- end}}
	;;
{{- with .C.Setup}}
setup)
	shift
	(cd "$DIR" && CHANGED=$(changed_env) {{with $.C.Name}}CONTAINER={{q .}} {{end}}sh ./{{q .}} "$@")
	;;
{{- end}}
{{- if .C.Check}}
check)
{{- if .Owners}}
	escalate "$@"
{{- end}}
	run_check
	echo "the check passed"
	;;
{{- end}}
up) compose up -d --remove-orphans ;;
down) compose down ;;
status) compose ps ;;
logs) shift; compose logs "$@" ;;
uninstall)
{{- with .C.Teardown}}
	(cd "$DIR" && sh ./{{q .}})
{{- end}}
	compose down --remove-orphans
	echo "stopped; $DIR and what the container kept in it are left in place"
	;;
*)
	awk 'NR > 1 && /^#/ { print; next } NR > 1 { exit }' "$0" >&2
	exit 2
	;;
esac
`

// ctlLinux is the ctl of a bundle for Linux. It registers the program as a
// systemd system service that runs as whoever owns the bundle's directory:
// it starts at boot, and systemd restarts it when it exits. Registering needs
// root, so ctl reruns itself through sudo when it is not.
const ctlLinux = `#!/bin/sh
# ctl for {{.M.Node}}/{{.M.Instance}} ({{.M.Service}}), written by {{.Writer}}.
#
#   ./ctl install      copy into the install dir, register with systemd,
#                      link commands, start
#   ./ctl uninstall    stop, unregister, unlink; --purge also deletes var/
#   ./ctl start | stop | reload | status | logs
#   ./ctl link | unlink    put the bundle's commands on the owner's $PATH
#   ./ctl run          run in the foreground, for debugging
#
# The bundle may be unpacked anywhere. install copies ctl, bin/, conf/ and
# manifest.yaml into DIR, replacing what was there and keeping DIR/var, the
# program's state; the unpacked bundle may then be deleted. The program runs
# as the owner of the unpacked bundle, with DIR/var as its working directory.
set -eu

HERE=$(cd "$(dirname "$0")" && pwd -P)
DIR={{.Dir}}
LABEL={{.Label}}
UNIT="/etc/systemd/system/$LABEL.service"
# The program comes from its {{.Source}} source; BIN is its directory.
BIN={{.BinDir}}
# requires fails install when a program the bundle runs with is missing.
requires() {
	for p in {{.Requires}}; do
		command -v "$p" >/dev/null 2>&1 || { echo "this bundle needs $p on \$PATH; install it and run ./ctl install again" >&2; exit 1; }
	done
}
# notice tells what only the running program knows; it never fails ctl.
notice() {
	set -- {{.Notice}}
	[ $# -gt 0 ] && [ -x "$1" ] || return 0
	"$@" || true
}
install_binary() {
	{{.InstallBinary}}
}
self_signed() {
	{{.SelfSigned}}
}
OWNER=$(stat -c %U "$HERE")
GROUP=$(stat -c %G "$HERE")
SHIMS="$(getent passwd "$OWNER" | cut -d: -f6)/.local/bin"
EXPOSE="{{.Expose}}"
# A shim carries this line, which is how unlink knows it is this bundle's.
MARK="# {{.Tool}}-bundle: $DIR"

command_line() { set -- {{.Args}}; for a; do printf '%s\n' "$a"; done; }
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
	rm -rf "$DIR/bin" "$DIR/conf"
	for f in ctl manifest.yaml bin conf; do
		[ ! -e "$HERE/$f" ] || cp -a "$HERE/$f" "$DIR/$f"
	done
	mkdir -p "$DIR/bin"
	chown -R "$OWNER:$GROUP" "$DIR/ctl" "$DIR/manifest.yaml" "$DIR/bin" "$DIR/conf"
	echo "installed into $DIR; $HERE may be deleted"
}

write_unit() {
	install -d -o "$OWNER" -g "$GROUP" -m 700 "$DIR/var"
	{
		echo "# Written by $DIR/ctl. Do not edit: rebuild the bundle."
		echo "[Unit]"
		echo "Description={{.M.Service}} {{.M.Node}}/{{.M.Instance}}"
		echo "Wants=network-online.target"
		echo "After=network-online.target"
		echo
		echo "[Service]"
		echo "User=$OWNER"
		echo "Group=$GROUP"
		echo "WorkingDirectory=$(unit_path "$DIR/var")"
		env_files | while IFS= read -r f; do echo "EnvironmentFile=$(unit_path "$f")"; done
		printf 'ExecStart='
		command_line | while IFS= read -r a; do printf '%s ' "$(unit_word "$a")"; done
		echo
		hook ExecStartPre {{.HookStart}}
		hook ExecStopPost {{.HookStop}}
		echo "Restart=always"
		echo "RestartSec=5"
		echo "NoNewPrivileges=true"
		# The program gets these capabilities and no other; none is written
		# as an empty bounding set, which keeps none.
		echo "AmbientCapabilities={{.Capabilities}}"
		echo "CapabilityBoundingSet={{.Capabilities}}"
		# State a program keeps under XDG directories, such as a web
		# server's certificates, stays in var/ with the rest of it.
		echo "Environment=$(unit_word "XDG_DATA_HOME=$DIR/var/share") $(unit_word "XDG_CONFIG_HOME=$DIR/var/config") $(unit_word "XDG_STATE_HOME=$DIR/var/state") $(unit_word "XDG_CACHE_HOME=$DIR/var/cache")"
		echo
		echo "[Install]"
		echo "WantedBy=multi-user.target"
	} >"$UNIT.tmp"
	mv "$UNIT.tmp" "$UNIT"
	systemctl daemon-reload
}

link() {
	[ -n "$EXPOSE" ] || return 0
	install -d -o "$OWNER" -g "$GROUP" "$SHIMS"
	for name in $EXPOSE; do
		shim="$SHIMS/$name"
		if [ -e "$shim" ] && ! grep -qxF "$MARK" "$shim"; then
			echo "$shim exists and is not this bundle's; not replacing it" >&2
			exit 1
		fi
		printf '#!/bin/sh\n%s\nexec "%s/%s" "$@"\n' "$MARK" "$BIN" "$name" >"$shim"
		chown "$OWNER:$GROUP" "$shim"
		chmod 755 "$shim"
	done
}

unlink_shims() {
	for name in $EXPOSE; do
		shim="$SHIMS/$name"
		if [ -f "$shim" ] && grep -qxF "$MARK" "$shim"; then rm -f "$shim"; fi
	done
}

case "${1:-}" in
install) requires; as_root "$@"; copy_in; install_binary; self_signed; write_unit; systemctl enable "$LABEL"; systemctl restart "$LABEL"; systemctl --no-pager status "$LABEL" | head -n 3; notice ;;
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
logs) shift; journalctl --no-pager -u "$LABEL" -n 100 "$@" ;;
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
*) sed -n '2,13p' "$0" | sed 's/^# \{0,1\}//' >&2; exit 2 ;;
esac
`
