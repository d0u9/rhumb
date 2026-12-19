package deploy

var dnfManager = packageManager{
	name: "dnf", install: "dnf", query: "rpm", separator: "-",
	functions: `
package_version() {
 version=$(rpm -q --qf '%{EVR}' "$1" 2>/dev/null) || { [ "$?" = 1 ] && return 0; return 1; }
 printf '%s' "$version"
}
package_plan() {
 status=0
 plan=$(dnf --assumeno "$@" 2>&1) || status=$?
 if [ "$status" != 1 ] || ! printf '%s\n' "$plan" | grep -Eq '^Installing:' ||
    ! printf '%s\n' "$plan" | grep -Eq 'Operation aborted|Operation cancelled' ||
    printf '%s\n' "$plan" | grep -Eiq 'upgrad|downgrad|remov|eras|replac|obsolet|reinstall|skip|conflict'; then
  printf '%s\n' "$plan" >&2
  return 1
 fi
 printf '%s\n' "$plan" | sed -n '/^Installing:/,$p'
}
`,
	args: "--cacheonly --setopt=install_weak_deps=False install",
}
