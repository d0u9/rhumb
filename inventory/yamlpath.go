package inventory

import (
	"reflect"
	"strings"

	yaml "gopkg.in/yaml.v3"
)

// The top-level documents of the root's shared files, as decoded.
type (
	usersFile struct {
		Sets  map[string][]string `yaml:"sets"`
		Users map[string]User     `yaml:"users"`
	}
	routesFile struct {
		Routes map[string]yaml.Node `yaml:"routes"`
	}
	linksFile struct {
		Links map[string]Link `yaml:"links"`
	}
	hostsFile struct {
		Hosts   map[string]Host   `yaml:"hosts"`
		Devices map[string]Device `yaml:"devices"`
	}
	networksFile struct {
		Networks  []Network `yaml:"networks"`
		Universal string    `yaml:"universal"`
	}
)

// Field names one field of an inventory type, "Type.Field": a struct
// written in a file, or a shared file's document ("usersFile.Sets").
type Field string

var fieldTypes = map[string]reflect.Type{}

func init() {
	for _, t := range []reflect.Type{
		reflect.TypeFor[Artifact](), reflect.TypeFor[ArtifactExport](), reflect.TypeFor[Node](), reflect.TypeFor[Program](), reflect.TypeFor[Instance](),
		reflect.TypeFor[Override](), reflect.TypeFor[Profile](), reflect.TypeFor[User](),
		reflect.TypeFor[Credential](), reflect.TypeFor[Route](), reflect.TypeFor[Link](),
		reflect.TypeFor[Host](), reflect.TypeFor[Interface](), reflect.TypeFor[InterfaceAddress](),
		reflect.TypeFor[Device](), reflect.TypeFor[Attachment](), reflect.TypeFor[Naming](), reflect.TypeFor[Endpoint](), reflect.TypeFor[AddressRef](),
		reflect.TypeFor[nodeFile](), reflect.TypeFor[instancesRef](), reflect.TypeFor[usersFile](), reflect.TypeFor[routesFile](),
		reflect.TypeFor[linksFile](), reflect.TypeFor[hostsFile](), reflect.TypeFor[networksFile](),
		reflect.TypeFor[Network](), reflect.TypeFor[ContainerNetwork](), reflect.TypeFor[portYAML](), reflect.TypeFor[ProcessDecl](),
	} {
		fieldTypes[t.Name()] = t
	}
}

// YAMLKey is the key a file writes a field under, read from the field's
// yaml tag. It panics on a field with no key, so a wrong name fails the
// first test that builds a path with it.
func YAMLKey(f Field) string {
	typ, name, _ := strings.Cut(string(f), ".")
	t, ok := fieldTypes[typ]
	if !ok {
		panic("inventory: no YAML type " + typ)
	}
	field, ok := t.FieldByName(name)
	key, _, _ := strings.Cut(field.Tag.Get("yaml"), ",")
	if !ok || key == "" || key == "-" {
		panic("inventory: " + string(f) + " is not written under a key")
	}
	return key
}

// InstanceLocator is the path segment selecting an instance by its id in
// a sequence of instances, or the file's own mapping when the file is
// that one instance.
func InstanceLocator(name string) string { return "id=" + name }

// InstancePath is where an instance or override written at path is, on a
// node whose file is nodePath.
func InstancePath(nodePath, path, name string) []string {
	if path == nodePath {
		return []string{YAMLKey("nodeFile.Instances"), InstanceLocator(name)}
	}
	return []string{InstanceLocator(name)}
}
