package deploy

// ctlDocker is the control script of a container bundle.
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

# Save an earlier backup when the same path changes between file and
# directory again: neither shape can share its original backup path. One
# earlier backup is kept per path, replacing the one before it.
archive_backup() {
	saved="$BACKUP/.previous/${1#"$BACKUP"/}"
	rm -rf -- "$saved"
	mkdir -p "$(dirname "$saved")"
	give_dirs "$(dirname "$saved")"
	mv -- "$1" "$saved"
}

make_backup_dirs() {
	[ -d "$1" ] && return 0
	make_backup_dirs "$(dirname "$1")"
	if [ -e "$1" ] || [ -L "$1" ]; then archive_backup "$1"; fi
	mkdir -- "$1"
}

backup() {
	case $1 in
	"$DIR"/*)
		b="$BACKUP/${1#"$DIR"/}"
		mkdir -p "$BACKUP" && chmod 700 "$BACKUP"
		give "$BACKUP"
		make_backup_dirs "$(dirname "$b")"
		if [ -d "$b" ] && [ ! -L "$b" ]; then archive_backup "$b"; fi
		;;
	*) b="$1.bak"; mkdir -p "$(dirname "$b")" ;;
	esac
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

# PLACED lists every path the last successful install placed.
PLACED="$DIR/.{{.Tool}}-placed"
# Check that casing is the only difference. Multiple directory entries
# can share an inode through hard links, so refuse ambiguous matches.
unique_entry() {
	found=no
	for actual in "${1%/*}"/* "${1%/*}"/.[!.]* "${1%/*}"/..?*; do
		[ ! -L "$actual" ] && [ "$actual" -ef "$1" ] || continue
		[ "$found" = no ] || return 1
		found=yes
	done
	[ "$found" = yes ]
}

same_entry() {
	[ "$1" = "$2" ] && return 0
	[ ! -L "$1" ] && [ ! -L "$2" ] && [ "$1" -ef "$2" ] || return 1
	[ "${1%/*}" -ef "${2%/*}" ] || return 1
	[ "${1##*/}" = "${2##*/}" ] || unique_entry "$1"
}

# A previous path can give way to a new one if it is no longer placed.
stale() {
	[ -f "$PLACED" ] || return 1
	while IFS= read -r old; do
		if [ -n "$old" ] && ! kept "$old" && same_entry "$old" "$1"; then return 0; fi
	done <"$PLACED"
	return 1
}

stale_below() {
	[ -f "$PLACED" ] || return 1
	while IFS= read -r old; do
		case $old in "$DIR"/*) ;; *) continue ;; esac
		kept "$old" && continue
		[ -e "$old" ] || [ -L "$old" ] || continue
		ancestor=${old%/*}
		while [ -n "$ancestor" ] && [ "$ancestor" != "$DIR" ]; do
			same_entry "$ancestor" "$1" && return 0
			ancestor=${ancestor%/*}
		done
	done <"$PLACED"
	return 1
}

refuse_path() {
	printf 'cannot install over untracked path %s\n' "$1" >&2
	return 1
}

check_parents() {
	parent=$1
	while [ "$parent" != / ] && [ ! -d "$parent" ]; do
		if { [ -e "$parent" ] || [ -L "$parent" ]; } && ! stale "$parent"; then
			refuse_path "$parent"
			return 1
		fi
		parent=$(dirname "$parent")
	done
}

# A directory can give way to a file only if all of its current
# contents belong to placements that this install removes.
check_file_path() {
	check_parents "$(dirname "$1")" || return 1
	[ -d "$1" ] || return 0
	[ ! -L "$1" ] || { refuse_path "$1"; return 1; }
	case $1 in
	"$DIR"/*) ;;
	*) refuse_path "$1"; return 1 ;;
	esac
	entries=$(find "$1" -depth -print) || return 1
	printf '%s\n' "$entries" | while IFS= read -r entry; do
		if [ -d "$entry" ] && [ ! -L "$entry" ]; then
			stale_below "$entry" && continue
		else
			stale "$entry" && continue
		fi
		refuse_path "$entry"
		exit 1
	done
}

check_placements() {
{{- range .Creates}}
	check_parents {{q .Dir}} || return 1
{{- end}}
{{- range .Places}}
	check_file_path {{q .To}} || return 1
{{- end}}
	:
}

# Clear the previous placements that would block or alias new paths.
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
			while [ "$d" != "$DIR" ]{{if .PreservedDirs}} && removable_dir "$d"{{end}} && rmdir "$d" 2>/dev/null; do d=$(dirname "$d"); done
			;;
		*)
			mv -f -- "$p" "$p.bak"
			echo "removed $p; kept as $p.bak"
			;;
		esac
	done <"$PLACED"
}

{{- if .PreservedDirs}}
# removable_dir succeeds when install may remove the empty directory.
removable_dir() {
	case $1 in {{.PreservedDirs}}) return 1 ;; esac
}
{{- end}}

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
{{- range .StagedDirs}}
	mkdir -p "$STAGE/"{{q .}}
{{- end}}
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
	cmp -s "$HERE/compose.yaml" "$DIR/compose.yaml" || return 0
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
	forget_stale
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
	check_placements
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
