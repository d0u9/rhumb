package deploy

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/internal/hostprogram"
)

type packageManager struct {
	name, install, query, separator, args, functions string
	// native are the distributions made with it, by the names distributionShell reads.
	// They stay in code by the maintainer's decision: no user would set them differently.
	native []string
	// planned is an awk condition on a line of its plan that installs the package n.
	planned string
}

// packageManagers is one adapter for each of hostprogram.PackageManagers().
var packageManagers = []packageManager{aptManager, dnfManager}

func packageIDs(s hostprogram.Service, source binarySource) []string {
	ids := slices.Sorted(maps.Keys(s.Packages))
	if !source.usesPackage() {
		ids = slices.DeleteFunc(ids, func(id string) bool { return id == s.Binary.Package })
	}
	return ids
}

func packageSummary(s hostprogram.Service, source binarySource) string {
	var parts []string
	for _, id := range packageIDs(s, source) {
		for _, m := range packageManagers {
			pins := s.Packages[id][m.name]
			for _, distribution := range pins.Distributions() {
				p := pins[distribution]
				parts = append(parts, fmt.Sprintf("%s (%s): %s %s", id, strings.TrimSpace(m.name+" "+distribution), p.Name, cmp.Or(p.Version, "as offered")))
			}
		}
	}
	return strings.Join(parts, ", ")
}

func packageScript(s hostprogram.Service, source binarySource) string {
	ids := packageIDs(s, source)
	if len(ids) == 0 {
		return "install_packages() { :; }"
	}
	var tests, natives, branches strings.Builder
	for _, m := range packageManagers {
		fmt.Fprintf(&tests, " if command -v %s >/dev/null && command -v %s >/dev/null; then managers=\"$managers %s\"; fi\n", m.install, m.query, m.name)
		fmt.Fprintf(&natives, "  %s) own=%s ;;\n", strings.Join(m.native, " | "), m.name)
		fmt.Fprintf(&branches, " ' %s')\n%s\n", m.name, m.functions)
		branches.WriteString(" check_versions() {\n")
		for _, id := range ids {
			branches.WriteString(requirePackage(m, id, s.Packages[id][m.name]))
		}
		fmt.Fprintf(&branches, " }\n check_versions\n set -- %s \"$@\"\n manager=%s planned=%s ;;\n", m.args, m.install, shQuote(m.planned))
	}
	return strings.NewReplacer("@distribution@", distributionShell, "@tests@", tests.String(), "@natives@", natives.String(), "@branches@", branches.String()).Replace(packageTransaction)
}

// requirePackage has m install, of pins, the package of the machine's distribution.
func requirePackage(m packageManager, id string, pins hostprogram.PackagePins) string {
	require := func(p hostprogram.PackagePin) string {
		wanted := p.Name
		if p.Version != "" {
			wanted += m.separator + p.Version
		}
		return fmt.Sprintf(" require_package %s %s %s %s\n", shQuote(id), shQuote(p.Name), shQuote(p.Version), shQuote(wanted))
	}
	if pin, one := pins[""]; one {
		return require(pin)
	}
	missing := fmt.Sprintf(" echo \"No %s package is declared for %s on ${distribution:-this distribution}${release:+ $release}. Nothing was changed.\" >&2; exit 1\n", m.name, id)
	names := pins.Distributions()
	if len(names) == 0 {
		return missing
	}
	var out strings.Builder
	keyword := "if"
	for _, name := range names {
		fmt.Fprintf(&out, " %s is_distribution %s; then\n %s", keyword, shQuote(name), require(pins[name]))
		keyword = "elif"
	}
	return out.String() + " else\n " + missing + " fi\n"
}

const packageTransaction = `
install_packages() (
 set -eu
 export LC_ALL=C
@distribution@ is_distribution() { [ "$1" = "$distribution-$release" ] || [ "$1" = "$distribution" ]; }
 managers=
@tests@
 # Another distribution's manager may be here too. The one of this distribution is its own.
 case "$managers" in
 *' '*' '*)
  for word in $distribution $like; do
   own=
   case $word in
@natives@
   esac
   case " $managers " in *" ${own:-none} "*) managers=" $own"; break ;; esac
  done
  ;;
 esac
 set --
 require_package() {
  current=$(package_version "$2") || exit 1
  printf 'System package %s: %s %s (installed: %s)\n' "$1" "$2" "${3:-as offered}" "${current:-absent}"
  if [ -n "$current" ]; then
   [ -z "$3" ] || [ "$current" = "$3" ] || { echo 'Refusing to change an installed version.' >&2; exit 1; }
  else
   [ "$checking" = before ] || { echo "Package $2 still missing." >&2; exit 1; }
   missing="$missing $4"
   names="$names $2"
  fi
 }
 checking=before
 missing= names=
 case "$managers" in
@branches@
 *) echo 'Cannot identify a unique supported system package manager.' >&2; exit 1 ;;
 esac
 [ -n "$missing" ] || exit 0
 # Every package argument has passed the package name and version grammar.
 set -f
 set -- "$@" $missing
 echo 'Global changes may install dependencies and run package scripts. Uninstall keeps packages.'
 printf 'Command: %s %s\n' "$manager${YES:+ -y}" "$*"
 approved=$(package_plan "$@") || { echo 'Cannot verify an install-only plan.' >&2; exit 1; }
 printf '%s\n' "$approved"
 # A name that another package only provides would be missing still, once that is
 # installed.
 for name in $names; do
  printf '%s\n' "$approved" | awk -v n="$name" "$planned { found = 1 } END { exit !found }" || {
   echo "No package is called $name here; another one provides it, whose name the plan gives. Write that name. Nothing was changed." >&2
   exit 1
  }
 done
 if [ -z "$YES" ]; then
  [ -t 0 ] || { echo 'Without a terminal, approve package installation with --yes.' >&2; exit 1; }
  ask 'Install these system packages?' || exit 1
 fi
 live=$(package_plan "$@") || exit 1
 [ "$approved" = "$live" ] || { echo 'Package plan changed. Run install again.' >&2; exit 1; }
 # Every supported manager takes -y before its command.
 "$manager" ${YES:+-y} "$@" || exit 1
 checking=after
 check_versions
)
`
