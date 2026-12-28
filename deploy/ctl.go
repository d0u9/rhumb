package deploy

// ctlDocker is the control script of a container bundle.
const ctlDocker = `#!/bin/sh
# ctl for {{.M.Node}}/{{.M.Instance}} ({{.M.Service}}), written by {{.Writer}}.
#
#   ./ctl install [--pull]  create networks and directories, install files{{if .Schedule}}, start the schedule{{if .Manual}} once ./ctl start says so{{end}}{{else if not .Manual}}, start{{end}};
#                      an image already here is kept unless --pull or the
#                      prompt asks for a newer one
{{- if .Schedule}}
#   ./ctl start | stop     resume the schedule, or pause it until start
#   ./ctl trigger      run it once now
{{- else}}
#   ./ctl start | stop     run it, or keep it stopped until start
{{- end}}
#   ./ctl restart | status | logs [-f] [-n lines]
{{- if .C.Check}}
#   ./ctl check        run the check against this bundle's files; change nothing
{{- end}}
{{- if .C.Setup}}
#   ./ctl setup [ARGS]  run the setup script again, with ARGS
{{- end}}
#   ./ctl uninstall    stop and remove the container; {{.C.Dir}} is kept
# --yes, or -y, after a command approves what it would ask about, for scripts,
# except what can lose data: starting with a data directory missing takes
# --accept-empty-data, installing over another instance --accept-takeover. A
# newer image is a choice, not an approval: --yes keeps the one here.
{{- if .Owners}}
# install requires explicit root invocation: some mounts belong to the
# program's user in the container. What it writes elsewhere stays the
# invoking user's.
{{- end}}
#
# install copies this bundle into {{.C.Dir}}, so the directory holds
# everything that manages the instance and can be moved as one. The bundle it
# came from may then be deleted.
#
# A replaced or removed file of {{.C.Dir}} is kept in its .{{.Tool}}-backup/;
# a replaced file elsewhere is kept there too, under .{{.Tool}}-external/ and its
# full path.
# install prints each output it changed or removed{{if .C.Setup}}; setup reads
# them, one per line, from the file CHANGED names{{end}}.
# COMPOSE overrides the compose command.
set -eu
umask 077

HERE=$(cd "$(dirname "$0")" && pwd -P)
LABEL={{.Label}}
DIR={{q .C.Dir}}
{{template "caller" .}}{{template "runtime" .}}OWN_ARGUMENTS='{{if .C.Setup}}setup{{end}}'
takes() {
	case $1 in install | start | restart)
		case $2 in --accept-external-storage | --accept-takeover{{if .C.Name}} | --accept-empty-data{{end}}) return 0 ;; esac ;;
	esac
	case "$1 $2" in 'install --pull' | 'uninstall --accept-external-storage') ;; *) return 1 ;; esac
}
{{template "options" .}}
{{template "limits_preflight" .}}
{{template "confine" .}}
{{template "access" .}}# A container network is created with its range; one already there is
# checked, never removed: other containers may be on it.
networks() {
{{- range .M.Networks}}
	if ! network_exists {{q .Name}}; then
		network_create {{q .Name}} {{q .Subnet}}{{with .Gateway}} {{q .}}{{end}}
	elif ! network_fits {{q .Name}} {{q .Subnet}}; then
		echo "container network {{.Name}} exists without subnet {{.Subnet}}: stop its containers, remove it, then run again" >&2
		exit 1
	fi
{{- end}}
{{- range .M.Memberships}}
	if ! network_exists {{q .Network}}; then
		if ! device_exists {{q .Parent}}; then
			echo "this machine has no network device {{.Parent}}, through which containers get on network {{.Network}}: create it, then run again" >&2
			exit 1
		fi
		member_network_create {{q .Network}} {{q .Subnet}} {{q .Gateway}} {{q .Parent}}
	elif ! member_network_fits {{q .Network}} {{q .Subnet}} {{q .Gateway}} {{q .Parent}}; then
		echo "container network {{.Network}} exists and does not lead through device {{.Parent}} with subnet {{.Subnet}} and gateway {{.Gateway}}: stop its containers, remove it, then run again" >&2
		exit 1
	fi
{{- end}}
	:
}

# give PATH hands what an install run as root wrote in the instance's
# directory back to the user who had it run. Anything outside that directory
# keeps the owner root gives it: a machine directory is not the user's.
give() {
	[ -n "$CALLER" ] || return 0
	case $1 in "$DIR" | "$DIR"/*) chown -h "$CALLER_UID:$CALLER_GID" "$1" ;; esac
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
# as_user runs env ARGS as the user who had ctl run as root, with that user's home,
# when there is one: what a script or the runtime does is then the same as without,
# and what it writes stays that user's.
as_user() {
	if [ -n "$CALLER" ]; then become "$CALLER" env "$@"; else env "$@"; fi
}
changed_env() { if [ -f "$CHANGED_LIST" ]; then echo "$CHANGED_LIST"; else echo /dev/null; fi; }

# BACKUP holds a copy of each file install replaces or removes, where a
# program reading a whole mounted directory does not see it.
BACKUP="$DIR/.{{.Tool}}-backup"

# backup_path FILE is where the copy of FILE goes. A file outside the
# instance's directory keeps its full path, under a name no output can take.
backup_path() {
	case $1 in
	"$DIR"/*) printf '%s\n' "$BACKUP/${1#"$DIR"/}" ;;
	*) printf '%s\n' "$BACKUP/.{{.Tool}}-external$1" ;;
	esac
}

# archive_backup BACKUP_ENTRY makes room for a newer backup: the entry moves to
# a .history.* directory of its own, under its path, so it still names its file.
archive_backup() {
	store=$(mktemp -d "$BACKUP/.history.XXXXXXXX")
	older="$store/${1#"$BACKUP"/}"
	mkdir -p "$(dirname "$older")"
	give_dirs "$(dirname "$older")"
	mv -- "$1" "$older"
}

make_backup_dirs() {
	[ -d "$1" ] && return 0
	make_backup_dirs "$(dirname "$1")"
	if [ -e "$1" ] || [ -L "$1" ]; then archive_backup "$1"; fi
	mkdir -- "$1"
}

# backup FILE keeps a copy of FILE, and leaves its path in b.
backup() {
	b=$(backup_path "$1")
	safe_path "$b"
	mkdir -p "$BACKUP"
	chmod 700 "$BACKUP"
	give "$BACKUP"
	make_backup_dirs "$(dirname "$b")"
	if [ -e "$b" ]; then archive_backup "$b"; fi
	give_dirs "$(dirname "$b")"
	(set -C; cat "$1" >"$b")
	give "$b"
}

# output_of PATH is the output a path of the instance's directory holds.
output_of() {
{{- if .RawRuntime}}
	echo "$1"
{{- else}}
	case $1 in {{.RuntimeDir}}/*) echo "${1#{{.RuntimeDir}}/}" ;; *) echo "$1" ;; esac
{{- end}}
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
	make_parents "$(dirname "$2")"
	give_dirs "$(dirname "$2")"
	printf '%s\n' "${2#"$DIR"/}" >>"$PLACING"
	give "$PLACING"
	if ! cmp -s "$ASSET_STAGE/files/$1" "$2"; then
		if [ -f "$2" ]; then
			backup "$2"
			case $2 in "$DIR"/*) ;; *) echo "replacing host path $2; a copy is in host path $b" ;; esac
		fi
		echo "changed $1"
		changed "$1"
	fi
	install -m "$3" "$ASSET_STAGE/files/$1" "$2"
	give "$2"
}

# kept says whether this install places FILE.
kept() {
	case $1 in
	{{.Kept}}) return 0 ;;
	esac
	return 1
}

# in_place says the bundle being run is the instance's directory itself.
in_place() { [ "$HERE" -ef "$DIR" ]; }

# An instance found away from DIR was moved. Running there would act on DIR,
# and install would start a new, empty instance.
check_home() {
	if ! in_place && [ -e "$HERE/.{{.Tool}}-placed" ]; then
		printf 'This instance belongs in host directory %s but is in host directory %s.\nMove it back, or set its dir to the new path and rebuild the bundle there.\n' "$DIR" "$HERE" >&2
		exit 1
	fi
}

# PLACED lists every path the last successful install placed. A path inside
# the instance's directory is written relative to it, so the record moves too.
PLACED="$DIR/.{{.Tool}}-placed"
read_record() { HOME_DIR="$DIR" awk '/^\// { print; next } NF { print ENVIRON["HOME_DIR"] "/" $0 }' "$1"; }
load_placed() {
	placed_paths=
	if [ -f "$PLACED" ]; then placed_paths=$(read_record "$PLACED"); fi
}
# PLACING lists the paths an unfinished install has placed so far. It is there from
# before the first file changes until the last one has.
PLACING="$DIR/.{{.Tool}}-placing"
# unfinished says that an install stopped on the way, so that only some of the files
# are new.
unfinished() { [ -f "$PLACING" ]; }
# adopt_interrupted lets a retry replace what the interrupted install placed.
adopt_interrupted() {
	unfinished || return 0
	ledger=$(mktemp "$DIR/.{{.Tool}}-placed.XXXXXXXX")
	{ [ ! -f "$PLACED" ] || cat "$PLACED"; cat "$PLACING"; } | sort -u >"$ledger"
	mv -f "$ledger" "$PLACED"
	give "$PLACED"
	: >"$PLACING"
	load_placed
}

# make_parents creates directories for container files. The runtime root
# stays private, while directories below it must be readable in a container
# that runs as another user.
make_parents() {
	case $1 in
	"$DIR/{{.RuntimeDir}}"/*)
		mkdir -p "$DIR/{{.RuntimeDir}}"
		(umask 022; mkdir -p "$1")
		;;
	*) mkdir -p "$1" ;;
	esac
}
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
	while IFS= read -r old; do
		if [ -n "$old" ] && ! kept "$old" && same_entry "$old" "$1"; then return 0; fi
	done <<EOF
$placed_paths
EOF
	return 1
}

stale_below() {
	while IFS= read -r old; do
		case $old in "$DIR"/*) ;; *) continue ;; esac
		kept "$old" && continue
		[ -e "$old" ] || [ -L "$old" ] || continue
		ancestor=${old%/*}
		while [ -n "$ancestor" ] && [ "$ancestor" != "$DIR" ]; do
			same_entry "$ancestor" "$1" && return 0
			ancestor=${ancestor%/*}
		done
	done <<EOF
$placed_paths
EOF
	return 1
}

refuse_path() {
	printf 'cannot install over untracked host path %s\n' "$1" >&2
	return 1
}

{{template "system_link" .}}safe_path() (
	case "$1" in /*) ;; *) refuse_path "$1"; exit 1 ;; esac
	case "$1/" in */../*|*/./*|*//*) refuse_path "$1"; exit 1 ;; esac
	p=$1
	while [ -n "$p" ]; do
		if [ -L "$p" ]; then
			system_link "$p" || { refuse_path "$p"; exit 1; }
		fi
		# Links above the instance are the administrator's choice.
		[ "$p" != "$DIR" ] || exit 0
		p=${p%/*}
	done
)
check_control() {
	safe_path "$DIR"
	for control in "$HERE/compose.yaml" "$PLACED" "$PLACING" "$DIR/compose.yaml" "$DIR/.{{.Tool}}-changed" "$DIR/.{{.Tool}}-restart-pending" "$DIR/.{{.Tool}}-scheduled"; do
		safe_path "$control"
		[ -e "$control" ] || continue
		[ -f "$control" ] || refuse_path "$control"
		links=$(find "$control" -links +1 -print) || refuse_path "$control"
		[ -z "$links" ] || refuse_path "$control"
	done
	safe_path "$BACKUP"
	load_placed
	while IFS= read -r old; do
		[ -z "$old" ] && continue
		case "$old" in "$DIR"/*) safe_path "$old" ;; esac
	done <<EOF
$placed_paths
EOF
	# A mount install does not create is the machine's own, such as a socket
	# reached through a link.
{{- range .C.Mounts}}
{{- if .Create}}
	safe_path {{q .Source}}
{{- end}}
{{- end}}
{{- range .AssetDirs}}
	safe_path "$DIR/"{{q .}}
{{- end}}
{{- range .Places}}
	safe_path {{q .To}}
	safe_path "$ASSET_STAGE/files/"{{q .From}}
{{- end}}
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
	[ ! -L "$1" ] || { refuse_path "$1"; return 1; }
	if [ ! -d "$1" ]; then
		[ -e "$1" ] || return 0
		if printf '%s\n' "$placed_paths" | grep -Fqx -- "$1"; then return 0; fi
		stale "$1" && return 0
		refuse_path "$1"
		return 1
	fi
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

# obsolete FILE says whether FILE, which an earlier install placed, is still
# there and not placed by this one. A directory at its path is not that file:
# an interrupted install, or the user, has put it there since.
obsolete() {
	[ -n "$1" ] && ! kept "$1" && { [ -L "$1" ] || { [ -e "$1" ] && [ ! -d "$1" ]; }; }
}

# check_backup FILE refuses, before install changes anything, a FILE whose
# backup cannot be kept: one that cannot be read, a link on the way to the
# backup, or a directory there that cannot be written.
check_backup() {
	if [ ! -r "$1" ]; then
		printf 'cannot keep a backup of host path %s: it cannot be read. No file was replaced.\n' "$1" >&2
		return 1
	fi
	b=$(backup_path "$1")
	for copy in "$BACKUP/x" "$b"; do
		holder=$(dirname "$copy")
		while [ ! -d "$holder" ] && [ "$holder" != / ]; do holder=$(dirname "$holder"); done
		if ! safe_path "$copy" 2>/dev/null || [ ! -w "$holder" ] || [ ! -x "$holder" ]; then
			printf 'cannot keep a backup of host path %s: host path %s is reached through a link or cannot be written. No file was replaced.\n' "$1" "$copy" >&2
			return 1
		fi
	done
}

# check_backups checks every file install is about to replace or remove.
check_backups() {
{{- range .Places}}
	if [ -f {{q .To}} ] && ! cmp -s "$ASSET_STAGE/files/"{{q .From}} {{q .To}}; then
		check_backup {{q .To}} || return 1
	fi
{{- end}}
	while IFS= read -r p; do
		case $p in "$DIR"/*) ;; *) continue ;; esac
		obsolete "$p" || continue
		check_backup "$p" || return 1
	done <<EOF
$placed_paths
EOF
}

check_placements() {
{{- range .Creates}}
	check_parents {{q .Dir}} || return 1
{{- end}}
{{- range .AssetDirs}}
	check_parents "$DIR/"{{q .}} || return 1
{{- end}}
{{- range .Places}}
	check_file_path {{q .To}} || return 1
{{- end}}
	check_backups
}

# Clear the previous placements that would block or alias new paths.
forget_stale() {
	while IFS= read -r p; do
		obsolete "$p" || continue
		case $p in
		"$DIR"/*)
			backup "$p"
			changed "$(output_of "${p#"$DIR"/}")"
			rm -f -- "$p"
			echo "removed ${p#"$DIR"/}; a copy is in host directory $BACKUP"
			d=$(dirname "$p")
			while [ "$d" != "$DIR" ]{{if .PreservedDirs}} && removable_dir "$d"{{end}} && rmdir "$d" 2>/dev/null; do d=$(dirname "$d"); done
			;;
		*)
			echo "Retained external file outside this instance: host path $p" >&2
			;;
		esac
	done <<EOF
$placed_paths
EOF
}

{{- if .PreservedDirs}}
# removable_dir succeeds when install may remove the empty directory.
removable_dir() {
	case $1 in {{.PreservedDirs}}) return 1 ;; esac
}
{{- end}}

# record_placed writes PLACED once every file is in place.
record_placed() {
	ledger=$(mktemp "$DIR/.{{.Tool}}-placed.XXXXXXXX")
	printf '%s\n' {{.RecordList}} >"$ledger"
	mv -f "$ledger" "$PLACED"
	give "$PLACED"
}
{{- if .C.Check}}
# STAGE is the bundle's files laid out as the instance's directory, for the
# check to read before install replaces anything.
STAGE="$DIR/.{{.Tool}}-next"
stage() {
	create_dirs
	# An interrupted check leaves its stage behind. The name is ctl's own.
	[ ! -L "$STAGE" ] || refuse_path "$STAGE"
	rm -rf "$STAGE"
	mkdir -m 700 "$STAGE" || refuse_path "$STAGE"
{{- range .StagedDirs}}
	(umask 022; mkdir -p "$STAGE/"{{q .}})
{{- end}}
{{- range .Staged}}
	(umask 022; mkdir -p "$(dirname "$STAGE/"{{q .Rel}})")
	install -m {{.Mode}} "$ASSET_STAGE/files/"{{q .From}} "$STAGE/"{{q .Rel}}
{{- end}}
{{- if .Schedule}}
	# The runtime is asked as CALLER, who has to read them.
	install -m 600 "$ASSET_STAGE/compose.check.yaml" "$STAGE/compose.check.yaml"
	[ -z "$CALLER" ] || chown -hR "$CALLER_UID:$CALLER_GID" "$STAGE"
{{- end}}
{{- range .Owners}}
	chown -R {{q .Owner}} "$STAGE/"{{q .Rel}}
{{- end}}
}

# pending says whether install would change a file of the instance's
# directory: replace one, or remove one the
# last install placed and this one does not.
pending() {
	# In place, the compose file that last ran is already overwritten.
	in_place && return 0
	cmp -s "$ASSET_STAGE/compose.yaml" "$DIR/compose.yaml" || return 0
{{- range .Staged}}
	cmp -s "$ASSET_STAGE/files/"{{q .From}} "$DIR/"{{q .Rel}} || return 0
{{- end}}
	while IFS= read -r p; do
		[ -z "$p" ] || kept "$p" || { [ ! -e "$p" ] && [ ! -L "$p" ]; } || return 0
	done <<EOF
$placed_paths
EOF
	return 1
}

# run_check runs the check against the staged files, in a throwaway
# container of the image that can write nothing and reach no network.
run_check() {
	stage
	echo 'checking the new files inside a container:' {{q .CheckLine}}
{{- range .UncheckedState}}
	printf 'the check cannot read the state at container path %s: another mount lies inside it\n' {{q .}}
{{- end}}
	ok=0
	compose_with "{{if .Schedule}}$STAGE{{else}}$ASSET_STAGE{{end}}/compose.check.yaml" run --rm --no-deps -T check || ok=$?
	rm -rf "$STAGE"
	if [ "$ok" != 0 ]; then
		echo "the check failed; nothing was installed" >&2
		exit 1
	fi
}
{{- end}}

{{- if .Owners}}
escalate() {
	[ "$(id -u)" = 0 ] || { echo "Owned mounts require a trusted root invocation; refusing automatic elevation." >&2; exit 1; }
}
{{- end}}

# check_layer refuses to replace management files another program wrote.
check_layer() {
	in_place && return 0
	for name in {{.LayerList}}; do safe_path "$DIR/$name"; done
	if [ -e "$DIR/ctl" ]; then
		sed -n 2p "$DIR/ctl" | grep -q '^# ctl for ' || refuse_path "$DIR/ctl"
		return
	fi
	for name in {{.LayerList}}; do
		[ "$name" = compose.yaml ] && [ -n "$placed_paths" ] && continue
		[ ! -e "$DIR/$name" ] || refuse_path "$DIR/$name"
	done
}

# install_layer copies the bundle into the instance's directory. ctl goes
# first: it marks the rest as this tool's, should the copy be interrupted.
install_layer() {
{{- if not .AssetDigest}}
	in_place && return 0
{{- end}}
	layer="$DIR/.{{.Tool}}-layer"
	rm -rf "$layer"
	mkdir -m 700 "$layer"
	for name in {{.LayerList}}; do
{{- if .AssetDigest}}
		if [ "$name" != ctl ]; then [ ! -e "$ASSET_STAGE/$name" ] || cp -Rp "$ASSET_STAGE/$name" "$layer/$name"; continue; fi
		in_place && continue
{{- end}}
		[ ! -e "$HERE/$name" ] || cp -Rp "$HERE/$name" "$layer/$name"
	done
	[ -z "$CALLER" ] || chown -hR "$CALLER_UID:$CALLER_GID" "$layer"
	for name in {{.LayerList}}; do
{{- if .AssetDigest}}
		if [ "$name" = ctl ] && in_place; then continue; fi
{{- end}}
		[ ! -d "$DIR/$name" ] || rm -rf "$DIR/$name"
		if [ -e "$layer/$name" ]; then mv -f "$layer/$name" "$DIR/$name"; else rm -f "$DIR/$name"; fi
	done
	rmdir "$layer"
}

create_dirs() {
	# The directories above are the machine's: the instance's own is private, and
	# whoever it belongs to has to reach it.
	(umask 022; mkdir -p "$(dirname "$DIR")")
	mkdir -p "$DIR"
	give "$DIR"
{{- range .Creates}}
{{- if .State}}
	# What is there already belongs to whom the program left it.
	if [ ! -e {{q .Dir}} ]; then
		make_parents {{q .Dir}}
		give_dirs {{q .Dir}}
		give_state {{q .Dir}}
	fi
{{- else}}
	make_parents {{q .Dir}}
	give_dirs {{q .Dir}}
	set_dir_mode {{.Mode}} {{q .Dir}}
{{- end}}
{{- end}}
}

install_files() {
	if [ -f "$PLACED" ]; then
		: >>"$PLACING"
		give "$PLACING"
	fi
	forget_stale
	create_dirs
{{- range .AssetDirs}}
	make_parents "$DIR/"{{q .}}
	give_dirs "$DIR/"{{q .}}
{{- end}}
{{- range .Places}}
	place {{q .From}} {{q .To}} {{.Mode}}
{{- end}}
	record_placed
{{- range .Owners}}
	chown -h {{q .Owner}} {{q .Source}}
{{- $mount := .}}
{{- range $.Places}}
	case {{q .To}} in {{q $mount.Source}}/*) chown -h {{q $mount.Owner}} {{q .To}} ;; esac
{{- end}}
{{- end}}
	install_layer
}

# Read the image metadata without pulling or creating a container.
image_storage() {
{{- if .C.Compose}}
	:
{{- else}}
	image={{q .C.Image}}
	targets=$(image_volumes "$image") || {
		echo "Cannot verify image volumes for $image before startup."
		return
	}
	printf '%s\n' "$targets" | while IFS= read -r target; do
		case "$target" in
		""{{range .C.Mounts}}|{{q .Target}}{{end}}{{range .C.Volumes}}|{{q .}}{{end}}{{range .C.Privileges.TmpfsPaths}}|{{q .}}{{end}}) ;;
		*) printf 'Anonymous image volume: container path %s is kept by the container runtime, outside host directory %s\n' "$target" "$DIR/{{.RuntimeDir}}" ;;
		esac
	done
{{- end}}
}

# want_pull says whether to pull a newer copy of WHAT, already here: yes
# with --pull, no with --yes or without a terminal, otherwise what the user
# answers.
want_pull() {
	[ -z "$PULL" ] || return 0
	[ -z "$YES" ] && [ -t 0 ] || return 1
	ask "Pull newer $1?"
}
{{- if not .C.Compose}}

# ensure_image puts the image here before storage is reviewed, so the review
# reads the image that runs; compose itself never pulls.
ensure_image() {
	image={{q .C.Image}}
	if ! image_exists "$image"; then
		image_pull "$image"
	elif [ "$1" = install ] && want_pull "$image"; then
		image_pull "$image"
	fi
{{- if not (or .C.User .C.Superuser)}}
	check_image_user "$image"
{{- end}}
}
{{- if not (or .C.User .C.Superuser)}}
# check_image_user stops when the image runs its program as the superuser, which nothing
# says it needs to be. A user is empty, a name or a number, and may have a group after it.
check_image_user() {
	user=$(image_user "$1") || { echo "Cannot tell whom the image $1 runs its program as. The instance was not changed." >&2; exit 1; }
	case ${user%%:*} in
	root) ;;
	*[!0]*) return 0 ;;
	esac
	! users_mapped || return 0
	echo "The image $1 runs its program as the superuser. Write account in the instance's deploy, or why the program needs it as container.superuser in the service's deploy.yaml, and build the bundle again. The instance was not changed." >&2
	exit 1
}
{{- end}}
{{- end}}

# SCHEDULED is there while a service manager starts what is in DIR on a schedule.
SCHEDULED="$DIR/.{{.Tool}}-scheduled"
{{- if .Schedule}}
MARK="# {{.Tool}}-bundle: $DIR"
# job_environment is what the service manager starts ctl with: the PATH of the
# system, after the directory of the runtime when that is elsewhere, and which
# runtime it is.
job_environment() {
	job_path=$SYSTEM_PATH
	found=$(as_user sh -c 'command -v "$1"' sh "$RUNTIME") || { echo "$RUNTIME is not on \$PATH" >&2; exit 1; }
	case ":$job_path:" in *":${found%/*}:"*) ;; *) job_path="${found%/*}:$job_path" ;; esac
	printf 'PATH=%s\n' "$job_path"
	runtime_environment
}
{{.Job}}
# check_runtime stops before anything changes when the user whose job it is cannot
# use the runtime: every run would fail, and only at its time.
check_runtime() {
	if ! runtime_answers; then
		echo "$OWNER, as whom the schedule starts the container, cannot use $RUNTIME, or it is not running. Nothing was changed." >&2
		exit 1
	fi
	above=$(dirname "$DIR")
	while [ ! -d "$above" ] && [ "$above" != / ]; do above=$(dirname "$above"); done
	if ! as_user test -x "$above"; then
		echo "$OWNER, as whom the schedule starts the container, cannot enter host directory $above. Nothing was changed." >&2
		exit 1
	fi
}
{{- if .C.Compose}}
stop_run() { project_stop; }
{{- else}}
stop_run() { compose stop; }
{{- end}}
# launch is what the service manager runs at each time. It ends as the program
# does, and says so with the exit code.
launch() {
	# At the start of the machine the runtime may not be up yet.
	n=0
	until runtime_answers; do
		[ "$n" -lt 60 ] || { echo 'the container runtime does not answer' >&2; exit 1; }
		sleep 1
		n=$((n + 1))
	done
{{- if .C.Compose}}
	cd "$DIR"
	export RUNTIME
	sh ./{{q .C.Run}} &
	script=$!
	# What the script started does not end with it.
	trap 'kill "$script" 2>/dev/null || :; project_stop; exit 143' TERM INT HUP
	wait "$script"
{{- else}}
	# A container of an earlier install is replaced here, once it is not running.
	compose up --no-start
	id=$(compose ps -a -q {{q .C.Name}})
	trap 'compose stop; exit 143' TERM INT HUP
	container_start "$id"
	while :; do
		# In the background, so that a signal does not wait for the program.
		container_wait "$id" &
		wait "$!" || sleep 1
		set -- $(container_state "$id")
		[ "${1:-}" = running ] || break
	done
	exit "${2:-1}"
{{- end}}
}
{{- else}}
# review_schedule stops an install that keeps the program running while the
# schedule of an earlier one would go on starting it.
review_schedule() {
	[ -e "$SCHEDULED" ] || return 0
	echo "The instance in host directory $DIR runs on a schedule, and this bundle keeps it running. Run the uninstall of the ctl that installed it first; it keeps the data. Nothing was changed." >&2
	exit 1
}
{{- end}}

# usage never fails the status.
usage() {
	ids=$(compose ps -q) || return 0
	[ -z "$ids" ] || container_usage $ids
}
# registered says whether the compose project in DIR has a container that this
# instance's compose file would leave behind.
registered() {
	[ ! -e "$SCHEDULED" ] || return 0
	[ -f "$DIR/compose.yaml" ] || return 1
	services=$(compose ps -a --format '{{"{{.Service}}"}}') || exit 1
	printf '%s\n' "$services" | grep -v '^$' | grep -Fxvq -- {{q .C.Name}}
}
{{- if .Schedule}}
{{- else if .C.Name}}
run_state() {
	if [ ! -f "$DIR/compose.yaml" ]; then echo absent; return; fi
	id=$(compose ps -a -q {{q .C.Name}}) || exit 1
	if [ -n "$id" ]; then container_state "$id"; else echo 'ended 0'; fi
}
{{- else}}
# The service's own compose file may have several containers: one that runs is
# enough to say that it does.
run_state() {
	if [ ! -f "$DIR/compose.yaml" ]; then echo absent
	elif [ -n "$(compose ps -q)" ]; then echo running
	else echo 'ended 0'; fi
}
{{- end}}
check_installed() { [ -f "$DIR/compose.yaml" ] || { echo 'not installed; run ./ctl install' >&2; exit 1; }; }
{{- if not .Schedule}}
run_when() {
{{- if .Manual}}
	echo 'starts only by ./ctl start'
{{- else if .C.Compose}}
	echo 'starts as its own compose file says'
{{- else}}
	if is_running; then echo 'starts with the container runtime'; else echo 'does not start with the container runtime until ./ctl start'; fi
{{- end}}
}
{{- end}}
show_logs() { {{if and .Schedule .C.Compose}}job_logs{{else}}compose logs --tail "$LINES" ${FOLLOW:+-f}{{end}}; }
{{template "run" .}}
{{- if not .Schedule}}
# bring_up starts the project.
{{- if or .Reload .RestartOn}} A container that went on as it was then reads its
# files anew. One started here has read them, and may be at work or not take commands
# yet. While an install is unfinished only some of the files are new, so one that runs
# is left as it is.
{{- end}}
bring_up() {
{{- if .RestartOn}}
	before=
	if [ -f "$DIR/.{{.Tool}}-restart-pending" ] && ! unfinished; then before=$(run_state); fi
{{- else if .Reload}}
	before=
	if ! unfinished; then before=$(run_state); fi
{{- end}}
	compose up -d
{{- if .RestartOn}}
	case $before in running* | restarting)
		after=$(run_state)
		if [ "$after" = "$before" ]; then compose restart {{q .C.Name}}; fi ;;
	esac
	unfinished || rm -f "$DIR/.{{.Tool}}-restart-pending"
{{- else if .Reload}}
	case $before in running*)
		after=$(run_state)
		if [ "$after" = "$before" ]; then compose exec {{q .C.Name}} {{.Reload}}; fi ;;
	esac
{{- end}}
}
# begin brings the project up, and finishes what an install left to do.
begin() {
	! unfinished || echo "An install into host directory $DIR did not finish, so some of its files are new and some are not. Run ./ctl install again." >&2
	bring_up
{{- with .C.Setup}}
	if [ -f "$CHANGED_LIST" ]; then run_setup; fi
{{- end}}
{{- if not .C.Compose}}
	watch_start
{{- end}}
}
{{- end}}
{{- with .C.Setup}}
# run_setup runs the setup script, and forgets the changes it was told of.
run_setup() {
	(cd "$DIR" && as_user CHANGED="$(changed_env)" RUNTIME="$RUNTIME" {{with $.C.Name}}CONTAINER={{q .}} {{end}}sh ./{{q .}})
	rm -f "$CHANGED_LIST"
}
{{- end}}
installed_storage() {
{{- if .C.Compose}}
	[ -f "$DIR/compose.yaml" ] || return 0
	ids=$(compose ps -aq) || { echo "Cannot verify existing Compose storage."; return; }
	for id in $ids; do inspect_storage "$id"; done
{{- else}}
	name={{q .C.Name}}
	names=$(container_names) || {
		echo "Cannot verify existing container storage."
		return
	}
	printf '%s\n' "$names" | grep -Fxq -- "$name" || return 0
	inspect_storage "$name"
{{- end}}
}
inspect_storage() {
	mounts=$(container_mounts "$1") || {
		echo "Cannot verify existing mounts for $1."
		return
	}
	# A container path is absolute, so " /" ends a source holding spaces. What
	# is in memory is no data to move.
	printf '%s\n' "$mounts" | while IFS= read -r mount; do
		case "$mount" in
		"" | "tmpfs "* | "bind $DIR/{{.RuntimeDir}}/"*) ;;
{{- range .C.Mounts}}{{if .External}}
		"bind "{{q .Source}}" /"*) ;;
{{- end}}{{end}}
{{- with .C.ComposeStorage}}{{range .External}}
		"bind "{{q .}}" /"*) ;;
{{- end}}{{end}}
		*)
			# The runtime may run in a virtual machine, whose paths those of its
			# volumes are.
			case $mount in "volume "*) side="container runtime's" ;; *) side=host ;; esac
			paths=${mount#* }
			printf 'Existing %s mount outside host directory %s: %s path %s -> container path /%s\n' \
				"${mount%% *}" "$DIR/{{.RuntimeDir}}" "$side" "${paths% /*}" "${paths##* /}"
			;;
		esac
	done
}
# review_instance stops before an installed instance is taken over by another,
# or starts without data it should have. A container whose directory holds no
# record of an install has lost that directory, so this is no first install.
review_instance() {
	if [ ! -f "$PLACED" ]; then
{{- with .C.Name}}
		if container_names 2>/dev/null | grep -Fxq -- {{q .}}; then
			printf 'Container %s exists, but host directory %s holds no installed instance and starts empty. Is its disk mounted?\n' {{q .}} "$DIR" >&2
			former=$(container_home {{q .}}) || former=
			case $former in
			'' | "$DIR") ;;
			*) printf 'It was started from host directory %s, whose data stays there. To move the instance, run ./ctl uninstall there, move that whole directory to host directory %s, and install again.\n' "$former" "$DIR" >&2 ;;
			esac
			accept_loss --accept-empty-data "$EMPTY"
		fi
{{- end}}
		return 0
	fi
	in_place || review_takeover
	missing=
{{- range .C.Mounts}}
{{- if and .Create (not .ReadOnly)}}
	[ -e {{q .Source}} ] || { missing=yes; printf 'Data directory is missing and starts empty: host path %s\n' {{q .Source}} >&2; }
{{- end}}
{{- end}}
	[ -z "$missing" ] || accept_loss --accept-empty-data "$EMPTY"
}
review_storage() {
	if [ "$1" = install ] || [ "$1" = start ]; then review_instance; fi
	extra_warnings=$(installed_storage
		if [ "$1" = install ] || [ "$1" = start ]; then image_storage; fi)
	confirm_storage "$DIR" "$extra_warnings" "$ACCEPT" "$1"
}

{{storage .M}}
{{template "base_tools" .}}ASSET_STAGE="$HERE"
{{- if .AssetDigest}}
{{template "checksum_tool" .}}{{template "asset_preflight" .}}
asset_entries() {
	for name in {{.LayerList}}; do
		[ "$name" != ctl ] || continue
		[ ! -e "$HERE/$name" ] || printf '%s\n' "$name"
	done
}
{{- end}}
check_home
{{- if .AssetDigest}}
case ${1:-} in
install|check)
	safe_path "$HERE/files"
	[ -d "$HERE/files" ] || refuse_path "$HERE/files"
	asset_preflight
	;;
esac
{{- end}}
check_control
{{- if .Schedule}}
case ${1:-} in install | start | restart | stop | trigger | uninstall) job_preflight "$1" ;; esac
case ${1:-} in install | start | restart | trigger) check_runtime ;; esac
{{- end}}
case ${1:-} in
install)
{{- if not .Schedule}}
	review_schedule
{{- end}}
{{- if .Owners}}
	escalate "$@"
{{- end}}
	runtime_preflight
	limits_preflight
	confine_preflight
	access_preflight
{{- if .C.Compose}}
	# Asked before anything changes, so an interrupted prompt changes nothing.
	pull_images=
	if want_pull images; then pull_images=yes; fi
{{- else}}
	ensure_image install
{{- end}}
	review_storage "$@"
{{- if .C.Check}}
	if pending; then run_check; fi
{{- end}}
{{- if .Schedule}}
	job_plan install
{{- end}}
	adopt_interrupted
	check_layer
	check_placements
{{- if .Schedule}}
	# No run is to begin while its files change.
	trap '{{if .AssetDigest}}rm -rf "$ASSET_STAGE"; {{end}}resume_schedule' EXIT
	pause_schedule
{{- end}}
	networks
	install_files
	confine_files
	rm -f "$PLACING"
{{- if .C.Compose}}
	if [ -n "$pull_images" ]; then compose pull; fi
{{- end}}
{{- if .Schedule}}
{{- if not .C.Compose}}
	# A run in progress goes on as it is, and the next one is of the new files.
	if ! is_running; then
		compose stop
		compose up --no-start
	fi
{{- end}}
{{- else if .Manual}}
	# Nothing starts, and what runs goes on with the new files.
	runs=
	if is_running; then runs=yes; {{if not .C.Compose}}bring_up; {{end}}fi
{{- else}}
	bring_up
{{- end}}
{{- if .C.Setup}}
{{- if and .Manual (not .C.Compose) (not .Schedule)}}
	# Without a container, ./ctl start runs it.
	if [ -n "$runs" ]; then run_setup; fi
{{- else}}
	run_setup
{{- end}}
{{- end}}
{{- if .Schedule}}
	: >"$SCHEDULED"
	give "$SCHEDULED"
	job_install
	echo "installed into host directory $DIR"
	say_status
{{- else if .C.Compose}}
	echo "installed into host directory $DIR{{if .Manual}}; ./ctl start brings it up{{end}}"
{{- else if .Manual}}
	if [ -n "$runs" ]; then watch_start; else echo "installed into host directory $DIR; ./ctl start runs it"; fi
{{- else}}
	watch_start
	echo "{{.C.Name}} started from host directory $DIR"
{{- end}}
	warn_open
	;;
{{- with .C.Setup}}
setup)
	shift
	(cd "$DIR" && CHANGED=$(changed_env) RUNTIME=$RUNTIME {{with $.C.Name}}CONTAINER={{q .}} {{end}}sh ./{{q .}} "$@")
	;;
{{- end}}
{{- if .C.Check}}
check)
{{- if .Owners}}
	escalate "$@"
{{- end}}
	limits_preflight
	confine_preflight
	access_preflight
{{- if not .C.Compose}}
	ensure_image check
{{- end}}
	run_check
	echo "the check passed"
	;;
{{- end}}
{{- if .Schedule}}
trigger) check_installed; job_trigger ;;
stop)
	check_installed
	job_stop
	stop_run
	;;
status) say_status; job_status; compose ps -a; usage ;;
launch) launch ;;
{{- else}}
stop) check_installed; compose stop ;;
status) say_status; compose ps; usage ;;
{{- end}}
start | restart)
	runtime_preflight
	limits_preflight
	confine_preflight
{{- if not .C.Compose}}
	ensure_image start
{{- end}}
	review_storage start
	check_installed
{{- if .Schedule}}
	job_start "$1"
	say_status
{{- else}}
	if [ "$1" = restart ]; then compose stop; fi
	begin
{{- end}}
	;;
logs) log_options "$@"; show_logs ;;
uninstall)
	review_storage "$@"
{{- if .Schedule}}
	job_plan uninstall
	job_remove
	rm -f "$SCHEDULED"
{{- end}}
{{- with .C.Teardown}}
	(cd "$DIR" && as_user RUNTIME="$RUNTIME" sh ./{{q .}})
{{- end}}
{{- if and .Schedule .C.Compose}}
	stop_run
{{- end}}
	compose down
	echo "stopped; host directory $DIR and what the container kept in it are left in place"
	;;
*)
	print_help >&2
	exit 2
	;;
esac
`
