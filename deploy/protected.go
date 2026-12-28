package deploy

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/hostprogram"
)

const recordSuffix = ".rhumb-managed"

var commandName = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.+-]*$`)

func hostPlan(m bundle.Manifest, svc hostprogram.Service, source binarySource, mgr manager, label string) []string {
	plan := mgr.registrations(m, label)
	if summary := packageSummary(svc, source); summary != "" {
		plan = append(plan, "System packages: "+summary)
	}
	if len(svc.Requires) > 0 {
		plan = append(plan, "Required on host: "+strings.Join(svc.Requires, ", "))
	}
	plan = append(plan, toolsPlan(machineTools(m, svc, source))...)
	if executable := source.externalExecutable(svc); executable != "" {
		plan = append(plan, "External executable: "+executable)
	}
	for _, name := range svc.Expose {
		plan = append(plan, "Optional link: "+commandsDir(m)+"/"+name)
	}
	return plan
}

// recordPath is where ctl keeps the receipt of a file it registered.
func recordPath(file string) string {
	return filepath.Join(filepath.Dir(file), "."+filepath.Base(file)+recordSuffix)
}

// openRecord finds the receipt ctl left beside a leftover, or "" for none.
// It refuses a receipt of another bundle and a file or backup changed since.
func openRecord(l Leftover) (string, error) {
	record := recordPath(l.Path)
	info, err := os.Lstat(record)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("unrecognized registration record %s", record)
	}
	owner, err := os.ReadFile(filepath.Join(record, "owner"))
	if err != nil {
		return "", err
	}
	if !strings.HasSuffix(strings.TrimSuffix(string(owner), "\n"), ":"+l.Bundle) {
		return "", fmt.Errorf("%s is registered to another bundle", l.Path)
	}
	for name, file := range map[string]string{"installed": l.Path, "baseline": filepath.Join(record, "original")} {
		if err := checkReceipt(filepath.Join(record, name), file); err != nil {
			return "", err
		}
	}
	return record, nil
}

// checkReceipt compares a file with the digest in a receipt that the shell's
// file_state wrote: "absent", or the metadata and the digest.
func checkReceipt(receipt, file string) error {
	recorded, err := os.ReadFile(receipt)
	if err != nil {
		return err
	}
	current := "absent"
	info, err := os.Lstat(file)
	if err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", file)
	}
	if err == nil {
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		current = fmt.Sprintf("%x", sha256.Sum256(data))
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	fields := strings.Fields(string(recorded))
	if len(fields) == 0 || fields[min(1, len(fields)-1)] != current {
		return fmt.Errorf("%s changed since it was registered; resolve it by hand", file)
	}
	return nil
}

// restoreRecord puts back what the bundle replaced at path, or removes it.
func restoreRecord(record, path string) error {
	err := os.Rename(filepath.Join(record, "original"), path)
	if errors.Is(err, fs.ErrNotExist) {
		err = os.Remove(path)
	}
	if err != nil {
		return err
	}
	return os.RemoveAll(record)
}

// protectedShell binds each approved action to the observed target and backup.
// Receipts live beside the target, outside the runtime and the replaceable bundle.
const protectedShell = checksumShell + systemPathShell + `{{define "protected"}}
pending_changes=
approved_changes=
record_dir() { printf '%s/.%s{{.RecordSuffix}}\n' "${1%/*}" "${1##*/}"; }
guard_fail() { printf 'Refusing unsafe, changed or unapproved system file: %s\n' "$1" >&2; exit 1; }
{{template "checksum_tool" .}}file_digest() { checksum_tool <"$1"; }
file_meta() { {{.FileMeta}} "$1"; }
file_state() (
	[ ! -L "$1" ] || guard_fail "$1"
	if [ ! -e "$1" ]; then echo absent; exit 0; fi
	[ -f "$1" ] || guard_fail "$1"
	meta=$(file_meta "$1") || exit 1
	sum=$(file_digest "$1") || exit 1
	printf '%s %s\n' "$meta" "$sum"
)
{{template "system_link" .}}check_parent() (
	case "$1" in /*) ;; *) guard_fail "$1" ;; esac
	p=${1%/*}
	while [ -n "$p" ]; do
		if [ -L "$p" ]; then
			system_link "$p" || guard_fail "$p"
		fi
		p=${p%/*}
	done
)
has_record() {
	[ -d "$(record_dir "$1")" ] &&	[ ! -L "$(record_dir "$1")" ] &&
	[ ! -L "$(record_dir "$1")/owner" ] &&
	[ -f "$(record_dir "$1")/owner" ] &&
	[ "$(cat "$(record_dir "$1")/owner")" = "$LABEL:$DIR" ]
}
# registered_elsewhere says how to move an instance whose record RECORD names another
# directory: installed in this one, it would start without what it keeps.
registered_elsewhere() {
	[ ! -L "$1" ] && [ ! -L "$1/owner" ] && [ -f "$1/owner" ] || guard_fail "$1"
	other=$(cat "$1/owner")
	case $other in
	"$LABEL:$DIR") guard_fail "$1" ;;
	"$LABEL":/*) other=${other#"$LABEL:"} ;;
	*) guard_fail "$1" ;;
	esac
	cat >&2 <<EOF
$LABEL is installed in $other, and this bundle installs it in $DIR, where it would start without its data. Nothing was changed.
To move it, run ./ctl uninstall in the old directory{{if not .Job}}, without --purge{{end}}. {{if .Job}}Move that whole directory to the new place{{else}}Move what it keeps in mnt/var/ to the new one{{end}}, and install again.
EOF
	exit 1
}
# Include the backup in every check. Never trust a missing or edited original.
observed() (
	check_parent "$1" || exit 1
	rec=$(record_dir "$1")
	now=$(file_state "$1") || exit 1
	if [ -L "$rec" ] || [ -e "$rec" ]; then
		has_record "$1" || registered_elsewhere "$rec"
		for key in owner installed baseline; do
			[ -f "$rec/$key" ] && [ ! -L "$rec/$key" ] || guard_fail "$rec"
		done
		base=$(file_state "$rec/original") || exit 1
		[ "$base" = "$(cat "$rec/baseline")" ] || guard_fail "$rec/original"
		[ "$now" = "$(cat "$rec/installed")" ] || guard_fail "$1"
		printf 'managed %s %s\n' "$now" "$base"
	else
		printf 'unmanaged %s\n' "$now"
	fi
)
change_key() (
	state=$(observed "$2") || exit 1
	printf '%s\n' "$@" "$state" | checksum_tool
)
plan_write() {
	change=$(change_key write "$@") || exit 1
	if [ -e "$1" ]; then
		printf 'REPLACE %s (mode %s, owner %s)\n' "$1" "$2" "$3" >&2
		if ! has_record "$1"; then printf 'BACKUP %s/original\n' "$(record_dir "$1")" >&2
		else printf 'Preserve existing baseline in %s\n' "$(record_dir "$1")" >&2; fi
	else
		printf 'CREATE %s (mode %s, owner %s)\n' "$1" "$2" "$3" >&2
	fi
	printf 'RECORD %s (private, mode 0700)\n' "$(record_dir "$1")" >&2
	pending_changes="$pending_changes|$change|"
}
plan_restore() {
	has_record "$1" || return 0
	change=$(change_key restore "$1") || exit 1
	if [ -f "$(record_dir "$1")/original" ]; then
		printf 'RESTORE %s from %s/original (original owner and mode)\n' "$1" "$(record_dir "$1")" >&2
	else
		printf 'REMOVE %s\n' "$1" >&2
	fi
	pending_changes="$pending_changes|$change|"
}
verify_registration() {
	has_record "$1" || guard_fail "$1"
	observed "$1" >/dev/null || guard_fail "$1"
}
purge_runtime() {
	check_parent "$ROOT/var/data"
	rm -rf "$ROOT/var"
}
plan_purge() {
	check_parent "$ROOT/var/data"
	[ ! -L "$ROOT" ] && [ ! -L "$ROOT/var" ] || guard_fail "$ROOT/var"
	printf 'DELETE all application data under %s/var\n' "$ROOT" >&2
	pending_changes="$pending_changes|purge|"
}
confirm_changes() {
	[ -z "$YES" ] || return 0
	[ -t 0 ] || { echo 'Without a terminal, approve these host changes with --yes.' >&2; return 1; }
	ask 'Apply these host changes?'
}
approve_changes() {
	[ -n "$pending_changes" ] || return 0
	printf 'Host registration for %s (%s)\n' "$LABEL" "$DIR" >&2
	confirm_changes || { echo 'Host changes cancelled.' >&2; exit 1; }
	approved_changes=$pending_changes
	pending_changes=
}
require_approval() {
	key=$(change_key "$@") || exit 1
	case "$approved_changes" in *"|$key|"*) ;; *) guard_fail "$2" ;; esac
}
guard_write() (
	set -eu
	umask 077
	require_approval write "$@"
	rec=$(record_dir "$1")
	tmp=$(mktemp "${1%/*}/.rhumb-new.XXXXXXXX")
	trap 'rm -f "$tmp"' EXIT
	cat >"$tmp"
	if [ "$3" != current ]; then chown "$3" "$tmp"; fi
	chmod "$2" "$tmp"
	require_approval write "$@"
	if ! has_record "$1"; then
		mkdir -m 700 "$rec"
		printf '%s\n' "$LABEL:$DIR" >"$rec/owner"
		if [ -e "$1" ]; then cp -p "$1" "$rec/original"; fi
		file_state "$rec/original" >"$rec/baseline"
		[ "$(cat "$rec/baseline")" = "$(file_state "$1")" ] || guard_fail "$1"
	fi
	[ ! -e "$rec/next" ] && [ ! -L "$rec/next" ] || guard_fail "$rec/next"
	(set -C; file_state "$tmp" >"$rec/next")
	mv -f "$tmp" "$1"
	mv -f "$rec/next" "$rec/installed"
)
guard_restore() (
	set -eu
	has_record "$1" || exit 0
	require_approval restore "$1"
	rec=$(record_dir "$1")
	if [ -f "$rec/original" ]; then
		mv -f "$rec/original" "$1"
	else
		rm -f "$1"
	fi
	rm -f "$rec/owner" "$rec/installed" "$rec/baseline"
{{with .ManagerState}}	rm -f "$rec/{{.}}"
{{end}}	rmdir "$rec"
)
{{end}}`
