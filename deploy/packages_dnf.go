package deploy

var dnfManager = packageManager{
	name: "dnf", install: "dnf", query: "rpm", separator: "-", native: []string{"fedora", "rhel", "centos"},
	planned: `$1 == n`,
	functions: `
package_version() {
 version=$(rpm -q --qf '%{EVR}' "$1" 2>/dev/null) || { [ "$?" = 1 ] && return 0; return 1; }
 printf '%s' "$version"
}
# dnf has no option that forbids changing what is installed, so its plan is read: a
# table under headings, and a summary that counts them. Both may say that packages are
# installed and nothing else; a heading nobody knows is refused like an upgrade.
package_plan() {
 status=0
 output=$(dnf --assumeno --cacheonly "$@" 2>&1) || status=$?
 plan=$(printf '%s\n' "$output" | awk '
  /^ *Package +Arch/ { table = 1; next }
  !table || done || /^=+$/ { next }
  /^Transaction Summary/ { summary = 1; print; next }
  summary && /^$/ { if (counted) done = 1; next }
  summary && /^ *(Install|Installing:) +[0-9]+ [Pp]ackages?$/ { counted = 1; print; next }
  summary { bad = 1; next }
  /^Installing( dependencies| weak dependencies)?:$/ { print; next }
  /^[^ ]/ || /^ +replacing / { bad = 1; next }
  { print }
  END { exit bad || !counted }') && [ "$status" = 1 ] || {
  printf '%s\n' "$output" >&2
  case $output in *[Cc]ache*) echo 'If it has no package lists yet, run dnf makecache as root, and install again.' >&2 ;; esac
  return 1
 }
 printf '%s\n' "$plan"
}
`,
	// The transaction keeps the package lists its plan was made of, and downloads the
	// packages.
	args: "'--setopt=*.metadata_expire=never' --setopt=install_weak_deps=False install",
}
