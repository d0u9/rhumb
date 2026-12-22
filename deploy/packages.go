package deploy

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// SystemPackage maps each supported package manager to an exact package.
type SystemPackage map[string]PackagePin

type PackagePin struct {
	Name    string `yaml:"name"`
	Version string `yaml:"version"`
}

type packageManager struct {
	name, install, query, separator, args, functions string
}

var packageManagers = []packageManager{aptManager, dnfManager}
var packageName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9+_.-]*$`)
var packageVersion = regexp.MustCompile(`^[0-9][a-zA-Z0-9+:_.~-]*$`)

func (s Service) checkPackages() error {
	if ref := s.Binary.Package; ref != "" && s.Packages[ref] == nil {
		return fmt.Errorf("binary.package %q is not declared in packages", ref)
	}
	seen := map[string]string{}
	for _, id := range slices.Sorted(maps.Keys(s.Packages)) {
		variants := s.Packages[id]
		if !labelWord.MatchString(id) || len(variants) == 0 {
			return fmt.Errorf("invalid or empty package %q", id)
		}
		for _, key := range slices.Sorted(maps.Keys(variants)) {
			if !slices.ContainsFunc(packageManagers, func(m packageManager) bool { return m.name == key }) {
				return fmt.Errorf("packages.%s: unknown package manager %q", id, key)
			}
			p := variants[key]
			if !packageName.MatchString(p.Name) || !packageVersion.MatchString(p.Version) {
				return fmt.Errorf("packages.%s.%s needs a valid package name and exact version", id, key)
			}
			k := key + "/" + p.Name
			if first, ok := seen[k]; ok {
				return fmt.Errorf("packages.%s and packages.%s both specify %s", id, first, k)
			}
			seen[k] = id
		}
	}
	return nil
}

func packageIDs(s Service, source binarySource) []string {
	ids := slices.Sorted(maps.Keys(s.Packages))
	if !source.usesPackage() {
		ids = slices.DeleteFunc(ids, func(id string) bool { return id == s.Binary.Package })
	}
	return ids
}

func packageSummary(s Service, source binarySource) string {
	var parts []string
	for _, id := range packageIDs(s, source) {
		for _, m := range packageManagers {
			if p, ok := s.Packages[id][m.name]; ok {
				parts = append(parts, fmt.Sprintf("%s (%s): %s %s", id, m.name, p.Name, p.Version))
			}
		}
	}
	return strings.Join(parts, ", ")
}

func packageScript(s Service, source binarySource) string {
	ids := packageIDs(s, source)
	if len(ids) == 0 {
		return "install_packages() { :; }"
	}
	var tests, branches strings.Builder
	for _, m := range packageManagers {
		fmt.Fprintf(&tests, " if command -v %s >/dev/null && command -v %s >/dev/null; then managers=\"$managers %s\"; fi\n", m.install, m.query, m.name)
		fmt.Fprintf(&branches, " ' %s')\n%s\n", m.name, m.functions)
		branches.WriteString(" check_versions() {\n")
		for _, id := range ids {
			p, ok := s.Packages[id][m.name]
			if !ok {
				fmt.Fprintf(&branches, " echo 'No %s declaration for %s' >&2; exit 1\n", m.name, id)
				break
			}
			fmt.Fprintf(&branches, " require_package %s %s %s %s\n", shQuote(id), shQuote(p.Name), shQuote(p.Version), shQuote(p.Name+m.separator+p.Version))
		}
		fmt.Fprintf(&branches, " }\n check_versions\n set -- %s \"$@\"\n manager=%s ;;\n", m.args, m.install)
	}
	return strings.NewReplacer("@tests@", tests.String(), "@branches@", branches.String()).Replace(packageTransaction)
}

const packageTransaction = `
install_packages() (
 set -eu
 export LC_ALL=C
 managers=
@tests@
 set --
 require_package() {
  current=$(package_version "$2") || exit 1
  printf 'System package %s: %s %s (installed: %s)\n' "$1" "$2" "$3" "${current:-absent}"
  if [ -n "$current" ]; then
   [ "$current" = "$3" ] || { echo 'Refusing to change an installed version.' >&2; exit 1; }
  else
   [ "$checking" = before ] || { echo "Package $2 still missing." >&2; exit 1; }
   missing="$missing $4"
  fi
 }
 checking=before
 missing=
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
