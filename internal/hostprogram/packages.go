package hostprogram

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// SystemPackage is, for each supported package manager, the package that gives what
// its key stands for.
type SystemPackage map[string]PackagePins

// PackagePins is the package of one manager by distribution: the ID of os-release(5),
// or ID-VERSION_ID for one release of it. The empty name stands alone, for a package
// that every distribution of the manager has.
type PackagePins map[string]PackagePin

// PackagePin is a package. Without a Version it is the one the distribution offers.
type PackagePin struct {
	Name    string `yaml:"name"`
	Version string `yaml:"version,omitempty"`
}

// UnmarshalYAML reads one package, or one for each distribution.
func (p *PackagePins) UnmarshalYAML(n *yaml.Node) error {
	var keys map[string]yaml.Node
	if err := n.Decode(&keys); err != nil {
		return err
	}
	if name, one := keys["name"]; one && name.Kind == yaml.ScalarNode {
		pin, err := parsePin(n)
		*p = PackagePins{"": pin}
		return err
	}
	out := PackagePins{}
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		value := keys[key]
		pin, err := parsePin(&value)
		if err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		out[key] = pin
	}
	*p = out
	return nil
}

func parsePin(n *yaml.Node) (PackagePin, error) {
	var pin PackagePin
	var keys map[string]yaml.Node
	if n.Kind != yaml.MappingNode || n.Decode(&keys) != nil {
		return pin, fmt.Errorf("line %d: a package is {name, version}, or one of these for each distribution", n.Line)
	}
	for key, value := range keys {
		if key != "name" && key != "version" {
			return pin, fmt.Errorf("line %d: field %s is neither name nor version", n.Line, key)
		}
		if value.ShortTag() == "!!null" {
			return pin, fmt.Errorf("line %d: %s is empty; write it, or leave it out", n.Line, key)
		}
	}
	return pin, n.Decode(&pin)
}

func (p PackagePins) MarshalYAML() (any, error) {
	if pin, one := p[""]; one {
		return pin, nil
	}
	return map[string]PackagePin(p), nil
}

// Distributions are the names p is written for, a release before the distribution it
// is of, which holds for every other one.
func (p PackagePins) Distributions() []string {
	names := slices.Sorted(maps.Keys(p))
	slices.SortStableFunc(names, func(a, b string) int { return len(b) - len(a) })
	return names
}

// PackageManagers is every package manager a package may be named for.
func PackageManagers() []string { return []string{"apt", "dnf"} }

var (
	packageID      = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	packageName    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9+_.-]*$`)
	packageVersion = regexp.MustCompile(`^[0-9][a-zA-Z0-9+:_.~-]*$`)
	// distribution is an ID of os-release(5), with a VERSION_ID or not.
	distribution = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)
)

func (s Program) checkPackages(open func(string) bool) error {
	if ref := s.Binary.Package; ref != "" && !open(ref) && s.Packages[ref] == nil {
		return fmt.Errorf("binary.package %q is not declared in packages", ref)
	}
	seen := map[string]string{}
	for _, id := range slices.Sorted(maps.Keys(s.Packages)) {
		variants := s.Packages[id]
		if !packageID.MatchString(id) || len(variants) == 0 {
			return fmt.Errorf("invalid or empty package %q", id)
		}
		for _, manager := range slices.Sorted(maps.Keys(variants)) {
			if !slices.Contains(PackageManagers(), manager) {
				return fmt.Errorf("packages.%s: unknown package manager %q", id, manager)
			}
			if err := variants[manager].check(open, seen, id, manager); err != nil {
				return err
			}
		}
	}
	return nil
}

// check refuses pins no manager could install, and a package that seen has already for
// the same distribution under another key than id.
func (p PackagePins) check(open func(string) bool, seen map[string]string, id, manager string) error {
	if len(p) == 0 {
		return fmt.Errorf("packages.%s.%s: names no package", id, manager)
	}
	for _, name := range p.Distributions() {
		pin, where := p[name], strings.TrimSuffix("packages."+id+"."+manager+"."+name, ".")
		if name != "" && !distribution.MatchString(name) {
			return fmt.Errorf("%s: %q is not the ID of a distribution in its os-release file, such as debian, or that with its VERSION_ID, such as debian-13", where, name)
		}
		if !open(pin.Name) && !packageName.MatchString(pin.Name) {
			return fmt.Errorf("%s needs a valid package name", where)
		}
		if pin.Version != "" && !open(pin.Version) && !packageVersion.MatchString(pin.Version) {
			return fmt.Errorf("%s: version %q is not an exact one", where, pin.Version)
		}
		key := manager + "/" + name + "/" + pin.Name
		if first, ok := seen[key]; ok {
			return fmt.Errorf("packages.%s and packages.%s both specify %s/%s", id, first, manager, pin.Name)
		}
		seen[key] = id
	}
	return nil
}
