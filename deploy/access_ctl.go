package deploy

import (
	"cmp"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/d0u9/rhumb/bundle"
)

// openDir is the mode of a directory every user may enter: only the runtime directory
// above it keeps the other users of the machine out.
const openDir = "0755"

// access is what ctl compares, before install changes anything, with whom the files and
// directories of an instance belong to.
type access struct {
	// Root is the runtime directory, which keeps the other users of the machine out.
	Root string
	// UID and GID are the account the program runs as. Both are empty when the image
	// says whom, or when no owner or mode keeps the program out.
	UID, GID string
	// Reads are the mounted files not every user may read, and Writes the directories
	// the program writes besides its state.
	Reads, Writes []accessPath
	// State are the directories of what the program keeps between runs.
	State []string
	// Placed are the directories a user who is not root puts files into.
	Placed []accessPath
}

// accessPath is a path of the instance as install leaves it: Mode is its own, and Dir
// that of the mounted directory it is in. UID and GID are empty for whoever installs.
type accessPath struct{ Path, Mode, Dir, UID, GID string }

// configDirMode is the mode install gives the directory of a mount that is no state.
func configDirMode(mt bundle.Mount) string { return cmp.Or(mt.Mode, openDir) }

func accessOf(m bundle.Manifest) access {
	c := m.Container
	out := access{Root: path.Join(c.Dir, bundle.RuntimeDir)}
	for _, mt := range c.Mounts {
		if mt.Create && !mt.State && mt.Owner == "" {
			out.Placed = append(out.Placed, accessPath{Path: mt.Source, Mode: configDirMode(mt)})
		}
	}
	uid, gid, _ := strings.Cut(c.User, ":")
	if !isNumber(uid) || !isNumber(gid) {
		return out
	}
	superuser := strings.Trim(uid, "0") == ""
	if superuser && holds(m, "CAP_DAC_OVERRIDE") {
		return out
	}
	out.UID, out.GID = uid, gid
	readsAll := superuser && holds(m, "CAP_DAC_READ_SEARCH")
	for _, mt := range c.Mounts {
		if mt.State {
			out.State = append(out.State, mt.Source)
			continue
		}
		owner, group, _ := strings.Cut(mt.Owner, ":")
		if mt.Create && !mt.ReadOnly {
			out.Writes = append(out.Writes, accessPath{Path: mt.Source, Mode: configDirMode(mt), UID: owner, GID: group})
		}
		// A mount of the machine's own directory is not the instance's to judge.
		if !readsAll && c.InRuntime(mt.Source) {
			out.Reads = append(out.Reads, mountedReads(m, mt, owner, group)...)
		}
	}
	return out
}

// mountedReads are the files install places in mt that not every user may read.
func mountedReads(m bundle.Manifest, mt bundle.Mount, owner, group string) []accessPath {
	dir := openDir
	if mt.Create {
		dir = configDirMode(mt)
	}
	var out []accessPath
	add := func(name, mode string) {
		// What is no number, such as u=rw, ctl cannot compare.
		bits, err := strconv.ParseUint(mode, 8, 32)
		if err != nil || bits&0o444 == 0o444 && dir == openDir {
			return
		}
		out = append(out, accessPath{name, fmt.Sprintf("%04o", bits), dir, owner, group})
	}
	for _, f := range m.Files {
		place := m.Container.PlaceOf(f)
		if place == mt.Source || strings.HasPrefix(place, mt.Source+"/") {
			add(place, f.Mode)
		}
	}
	if mt.FileMode != "" {
		add(mt.Source, mt.FileMode)
	}
	return out
}

func isNumber(s string) bool {
	_, err := strconv.ParseUint(s, 10, 32)
	return err == nil
}

// holds reports whether m's program, run as the superuser, has a capability.
func holds(m bundle.Manifest, name string) bool {
	if slices.Contains(m.Capabilities, name) {
		return true
	}
	return slices.Contains(defaultCapabilities, name) && !m.Drop.All() && !slices.Contains(m.Drop, name)
}

// accessShell is access_preflight, which stops an install that would leave the program
// unable to read its configuration or to write its data; what install sets the owners
// and modes of directories with; and warn_open. The rights of a user are judged by owner
// and mode alone: ctl does not see an access list or a further group.
const accessShell = `{{define "access"}}# owner_of PATH leaves its owner and group in uid and gid, and its mode in mode.
owner_of() {
	facts=$(ls -ldn "$1" | awk 'NR == 1 {
		for (i = 2; i <= 10; i += 3) {
			digit = 0
			if (substr($1, i, 1) != "-") digit += 4
			if (substr($1, i + 1, 1) != "-") digit += 2
			if (substr($1, i + 2, 1) !~ /[-ST]/) digit += 1
			digits = digits "" digit
		}
		print $3, $4, "0" digits
	}')
	uid=${facts%% *} mode=${facts##* }
	gid=${facts#* } gid=${gid%% *}
}
# dir_mode_fits MODE says whether the directory owner_of was asked about has at least the
# rights of an open MODE, which may have been widened for a program that writes there, or
# a closed MODE exactly.
dir_mode_fits() {
	case $1 in
	` + openDir + `) [ $((mode & $1)) = $(($1)) ] ;;
	*) [ "$mode" = "$1" ] ;;
	esac
}
# set_dir_mode MODE DIR leaves a directory alone whose mode fits: only its owner may set
# it, who need not be whoever installs.
set_dir_mode() {
	owner_of "$2"
	! dir_mode_fits "$1" || return 0
	case $1 in ` + openDir + `) chmod u+rwx,go+rx "$2" ;; *) chmod "$1" "$2" ;; esac
}
# user_text UID is how a message names a user.
user_text() {
	if known=$(id -un "$1" 2>/dev/null) && [ -n "$known" ]; then echo "$known (uid $1)"; else echo "uid $1"; fi
}
{{- with .Access}}
# check_placed_dir DIR QUOTED MODE checks that a user who is not root can put files into a
# directory that is there already, and set its mode.
check_placed_dir() {
	[ -d "$1" ] && [ "$(id -u)" != 0 ] || return 0
	owner_of "$1"
	[ "$uid" != "$(id -u)" ] || return 0
	if dir_mode_fits "$3" && [ -w "$1" ] && [ -x "$1" ]; then return 0; fi
	denied=yes
	cat >&2 <<EOF
Install puts configuration files into a directory that $(user_text "$(id -u)") cannot manage.
It belongs to $(user_text "$uid"), with mode $mode: host path $1
Take the directory back, then install again:

  sudo chown $(id -u):$(id -g) $2

If the program has to own it, write owner for this mount in the service's deploy.yaml instead.

EOF
}
{{- if .UID}}
RUNS_UID={{.UID}} RUNS_GID={{.GID}}
# allows NEED MODE UID GID says whether the program may do NEED, the sum of 4 to read, 2 to
# write and 1 to enter, with what has that mode, owner and group.
allows() {
	bits=$(($2))
	if [ "$3" = "$RUNS_UID" ]; then bits=$((bits >> 6)); elif [ "$4" = "$RUNS_GID" ]; then bits=$((bits >> 3)); fi
	[ $((bits & $1)) = "$1" ]
}
# check_read PATH MODE DIR_MODE UID GID
check_read() {
	if allows 4 "$2" "$4" "$5" && allows 1 "$3" "$4" "$5"; then return 0; fi
	unreadable="$unreadable  mode $2, of $(user_text "$4"): host path $1
"
}
# check_write DIR MODE UID GID. A directory that is there and stays open may let the
# program write already, by its mode or, where whoever installs is not root, its owner.
check_write() {
	if [ "$2" = ` + openDir + ` ] && [ -d "$1" ]; then
		owner_of "$1"
		widened=$((mode | $2)) holder=$3 holding=$4
		if [ "$(id -u)" != 0 ]; then holder=$uid holding=$gid; fi
		set -- "$1" "$widened" "$holder" "$holding"
	fi
	! allows 3 "$2" "$3" "$4" || return 0
	denied=yes
	cat >&2 <<EOF
The program runs as $(user_text "$RUNS_UID") and is to write into its configuration, but could not.
The directory will belong to $(user_text "$3"): host path $1
In the service's deploy.yaml, write owner: "$RUNS_UID:$RUNS_GID" for this mount and build the bundle
again. Each install then has to run as root.

EOF
}
# check_state DIR QUOTED checks a directory of what the program keeps. Install makes a
# missing one for whoever runs it, or, as root, for the program.
check_state() {
	if [ ! -e "$1" ]; then
		if [ "$(id -u)" = 0 ] || allows 3 ` + openDir + ` "$own_uid" "$own_gid"; then return 0; fi
		missing_state="$missing_state  host path $1
"
		return 0
	fi
	owner_of "$1"
	! allows 3 "$mode" "$uid" "$gid" || return 0
	foreign_state="$foreign_state  of $(user_text "$uid"), mode $mode: host path $1
"
	state_commands="$state_commands  sudo chown -hR $RUNS_UID:$RUNS_GID $2
"
	allows 3 "$mode" "$RUNS_UID" "$RUNS_GID" || state_commands="$state_commands  sudo chmod u+rwx $2
"
}
# refuse_state tells what to do about the data directories check_state found.
refuse_state() {
	command=$(quoted "$HERE/ctl")
	if [ -n "$foreign_state" ]; then
		denied=yes
		cat >&2 <<EOF
The program runs as $(user_text "$RUNS_UID") and cannot write to data it already has:
$foreign_state
Stop the program, give it the data, then install again. This is needed once: no install
changes the owner of data that is there. Each chown covers everything in the directory, and
who owned it before is not kept: look first whether other users have files there, which
their part of the program may need.

  $command stop
$state_commands  $command install

EOF
	fi
	if [ -n "$missing_state" ]; then
		denied=yes
		cat >&2 <<EOF
The program runs as $(user_text "$RUNS_UID") and could not write to its new data directories, which
$(user_text "$own_uid") would make for itself:
$missing_state
Install once as root, which gives them to the program:

  sudo $command install

Later installs need no root, until the service gets another data directory. If the data was
there before, do not install: find out first where it went, such as a disk not mounted.

EOF
	fi
}
# check_program compares what install will leave with the user the program runs as.
check_program() {
	own_uid=${CALLER_UID:-$(id -u)} own_gid=${CALLER_GID:-$(id -g)}
	unreadable= missing_state= foreign_state= state_commands=
{{- range .Reads}}
	check_read {{q .Path}} {{.Mode}} {{.Dir}} "{{or .UID "$own_uid"}}" "{{or .GID "$own_gid"}}"
{{- end}}
	if [ -n "$unreadable" ]; then
		denied=yes
		cat >&2 <<EOF
The program runs as $(user_text "$RUNS_UID") and could not read its configuration as install leaves it:
$unreadable
Do one of these in the service's deploy.yaml, and build the bundle again:
  - Write mode: "0644" for them, or for the mount they are in. Only the mode 0700 of the directory
    above then keeps other users of this machine from reading them: host path $DIR/` + bundle.RuntimeDir + `
  - For a directory under mounts, write owner: "$RUNS_UID:$RUNS_GID". Each install then has to run
    as root.

EOF
		if root_open; then
			printf 'That directory is open to them now, with mode %s. Before you write 0644, close it:\n\n' "$mode" >&2
			close_root
			echo >&2
		fi
	fi
{{- range .Writes}}
	check_write {{q .Path}} {{.Mode}} "{{or .UID "$own_uid"}}" "{{or .GID "$own_gid"}}"
{{- end}}
{{- range .State}}
	check_state {{q .}} {{q (q .)}}
{{- end}}
	refuse_state
}
{{- end}}
access_preflight() {
	denied=
{{- range .Placed}}
	check_placed_dir {{q .Path}} {{q (q .Path)}} {{.Mode}}
{{- end}}
{{- if .UID}}
	# A virtual machine between the two passes on owners in a way of its own.
	if own_kernel; then check_program; fi
{{- end}}
	[ -z "$denied" ] || { echo "Nothing was changed." >&2; exit 1; }
}
# give_state DIR hands a data directory install has just made to the program, where the
# node says whom it runs as and install can.
give_state() {
{{- if .UID}}
	[ "$(id -u)" != 0 ] || ! own_kernel || chown -h "$RUNS_UID:$RUNS_GID" "$1"
{{- else}}
	:
{{- end}}
}
# root_open says whether other users of the machine can get to the files of the instance.
root_open() {
	[ -d {{q .Root}} ] || return 1
	owner_of {{q .Root}}
	case $mode in *00) return 1 ;; esac
}
# close_root prints the command that keeps them out, after root_open.
close_root() {
	as=
	[ "$uid" = "$(id -u)" ] || as='sudo '
	printf '  %schmod 700 %s\n' "$as" {{q (q .Root)}} >&2
}
# warn_open tells of it once install is done.
warn_open() {
	root_open || return 0
	cat >&2 <<EOF
warning: other users of this machine can get into a directory of the instance, and read what
is open to them there, secrets in its configuration included. Its mode is $mode: host path $DIR/` + bundle.RuntimeDir + `
Install leaves that as it is. Unless they are meant to, close it:

EOF
	close_root
}
{{- end}}
{{end}}`
