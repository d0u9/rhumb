package deploy

var aptManager = packageManager{
	name: "apt", install: "apt-get", query: "dpkg-query", separator: "=", native: []string{"debian", "ubuntu"},
	planned: `$1 == "Inst" && ($2 == n || index($2, n ":") == 1)`,
	functions: `
# A package's own questions take their defaults under --yes.
if [ -n "$YES" ]; then export DEBIAN_FRONTEND=noninteractive; fi
package_version() {
 record=$(dpkg-query -W -f='${Status} ${Version}' "$1" 2>/dev/null) || { [ "$?" = 1 ] && return 0; return 1; }
 case "$record" in
  *" ok installed "*) printf '%s' "${record##* }" ;;
  *" config-files "*|*" not-installed "*) return 0 ;;
  *) echo 'Cannot verify package state.' >&2; return 1 ;;
 esac
}
package_plan() {
 plan=$(apt-get -s "$@") || return 1
 printf '%s\n' "$plan" | grep -Eq '^0 upgraded, [1-9][0-9]* newly installed, 0 to remove and [0-9][0-9]* not upgraded[.]$' || {
  printf '%s\n' "$plan" >&2
  return 1
 }
 printf '%s\n' "$plan"
}
`,
	args: "--no-upgrade --no-remove --no-install-recommends install",
}
