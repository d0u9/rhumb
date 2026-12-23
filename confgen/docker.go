package confgen

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/d0u9/rhumb/internal/argv"
	"github.com/d0u9/rhumb/internal/logging"
	"github.com/d0u9/rhumb/internal/releaseasset"
)

// DockerFilename is a service's description of how its program runs in a
// container: the image, where the container reads each rendered file, what
// state it keeps. It is data, not a template — the compose file is
// generated from it by the deployment tool — so every service's containers
// are started the same way and a service author writes no compose at all.
// Only a string value may hold an expression, and it is rendered with the
// instance's view.
const DockerFilename = "docker.yaml"

// Transports a port may declare in DockerFilename.
const (
	TransportTCP  = "tcp"
	TransportUDP  = "udp"
	TransportBoth = "both"
)

// DeployKeys are the keys an instance's `deploy` may write for a service
// that holds a DockerFilename, and what the service's own `defaults` may
// set. The set is fixed: the deployment tool reads every one, so a key it
// does not know is a typo rather than something a template might read.
var DeployKeys = []string{"image", "logging", "restart", "dir", "container_name", "hostname", "account", "dns", "volumes"}

// DefaultDir is where an instance of service is installed when neither its
// `deploy` nor the service's defaults write a dir: one place per service, so
// two instances on one machine need a dir each.
func DefaultDir(service string) string { return path.Join("/srv/docker", service) }

// WrittenDir is the directory an instance of service is installed in, as the
// files write it: its `deploy`'s dir, else the defaults', else DefaultDir. It
// is the one place that decides which; an expression in it is not rendered. A
// dir written empty is DefaultDir.
func (d Docker) WrittenDir(service string, deploy map[string]any) (string, error) {
	value, written := deploy["dir"]
	if !written {
		value = d.Defaults["dir"]
	}
	dir, ok := value.(string)
	if !ok && value != nil {
		return "", fmt.Errorf("deploy dir: %v is not a string", value)
	}
	return cmp.Or(dir, DefaultDir(service)), nil
}

// Transports is every transport a port listens on: both when its service's
// container publishes both, and otherwise protocol, what the port itself says.
func (d Docker) Transports(port, protocol string) []string {
	if d.Ports[port] == TransportBoth {
		return []string{TransportTCP, TransportUDP}
	}
	return []string{protocol}
}

// Privileges are the compose service keys a service may grant its
// container beyond what every container gets.
var Privileges = []string{"devices", "cap_add", "cap_drop", "sysctls", "read_only", "security_opt", "tmpfs"}

// Docker is a service's DockerFilename.
type Docker struct {
	Assets []releaseasset.ReleaseAsset `yaml:"assets,omitempty"`
	// Command replaces the image's default arguments.
	Command argv.List `yaml:"command"`
	// Ports gives each port the service listens on its transport. A port
	// the instance declares and this does not name is refused at render.
	Ports map[string]string `yaml:"ports"`
	// Files says where each rendered file goes, by output name. A file not
	// named here is still installed, into the instance's directory.
	Files map[string]DockerFile `yaml:"files"`
	// Runtime lists logical output directories carried inside the runtime tree.
	Runtime []string `yaml:"runtime"`
	// Mounts are directories of the instance's directory mounted into the
	// container, by their path there, which is their path among the
	// service's outputs: a mount holds every output below it.
	Mounts map[string]DockerMount `yaml:"mounts"`
	// State is what the program keeps between runs, by name: a directory
	// of the instance's directory, or a named volume. Reinstalling leaves
	// it alone.
	State map[string]DockerState `yaml:"state"`
	// Volumes are machine paths every instance mounts, in the shape of an
	// instance's deploy.volumes, which are added after them. A source that
	// renders empty drops its entry.
	Volumes []map[string]any `yaml:"volumes"`
	// Environment is set in the container as written.
	Environment map[string]string `yaml:"environment"`
	// Privileges are merged into the compose service as written; only the
	// keys in Privileges are allowed.
	Privileges map[string]any `yaml:"privileges"`
	// Reload is run in the container after it is started, for a program
	// that does not reread its configuration on its own.
	Reload []string `yaml:"reload"`
	// RestartOn names the outputs whose change restarts a running
	// container after install, for a program that reads them only at
	// start: an output path, or a directory ending in / for every output
	// below it. It excludes Reload.
	RestartOn []string `yaml:"restart_on"`
	// Check is a command run in a throwaway container of the image, with
	// the bundle's new files in place of the installed ones, before
	// install replaces any of them: the program's own configuration check.
	// It failing stops the install with nothing changed.
	Check []string `yaml:"check"`
	// Setup names a rendered file, a shell script, run on the machine
	// after the container is started, from the instance's directory, with
	// CONTAINER set to the container's name: what only this program needs
	// done once it is up, such as creating its accounts. It is rendered
	// like any other file of the service, so it reads the same values.
	Setup string `yaml:"setup"`
	// Compose names a rendered file that is the instance's compose file,
	// written by the service rather than generated: the way out for a
	// program the fields above cannot describe, such as several one-shot
	// containers. rhumb still creates the networks and the instance's
	// directory, installs the files and runs Setup; everything the compose
	// file itself says is the service's. With it, only Files, Setup,
	// Teardown, OneShot, ComposeStorage and a `dir` default may be written.
	Compose string `yaml:"compose"`
	// ComposeStorage says the storage of Compose has been reviewed. Nil
	// when the service does not say so.
	ComposeStorage *ComposeStorage `yaml:"compose_storage"`
	// OneShot says the compose file starts nothing on its own: every
	// container is run by something else, such as a timer, so installing
	// does not bring the project up.
	OneShot bool `yaml:"oneshot"`
	// Teardown names a rendered file, a shell script, run from the
	// instance's directory before its containers are stopped on uninstall:
	// the undoing of what Setup did outside the project, such as a timer.
	Teardown string `yaml:"teardown"`
	// Defaults are what an instance's `deploy` overrides, key by key.
	Defaults map[string]any `yaml:"defaults"`
}

// ComposeStorage is a service's word that it reviewed the storage of its own
// compose file, which rhumb does not read.
type ComposeStorage struct {
	// External is the machine paths outside the instance's runtime
	// directory that the compose file mounts by design. It is always
	// written: an empty list says there are none.
	External []string `yaml:"external"`
}

// DockerFile is where one rendered file goes.
type DockerFile struct {
	// Target mounts the file alone at this path in the container.
	Target string `yaml:"target"`
	// EnvFile hands the file to the container as its environment.
	EnvFile bool `yaml:"env_file"`
	// Host copies the file into this directory of the machine, outside the
	// instance's directory, and mounts nothing.
	Host string `yaml:"host"`
	// External says the file is outside the instance's runtime directory by
	// design, so storage checks do not report it. Only with Host.
	External bool `yaml:"external"`
	// Mode is the file's permission bits, 0644 unless written. An env
	// file is 0600, since only the runtime reads it.
	Mode string `yaml:"mode"`
}

// DockerMount is one directory of rendered files mounted into the
// container.
type DockerMount struct {
	Target string `yaml:"target"`
	// Writable mounts it read-write, for a program that writes its own
	// configuration back.
	Writable bool `yaml:"writable"`
	// Mode is the permission bits of the files in it, 0644 unless written.
	// A directory whose files no one else may read is itself 0700.
	Mode string `yaml:"mode"`
	// Owner is the numeric uid, or uid:gid, the directory and its files
	// belong to: the program's user inside the image, for a program that
	// refuses files it does not own. Setting it makes install run as root.
	Owner string `yaml:"owner"`
}

var ownerForm = regexp.MustCompile(`^[0-9]+(:[0-9]+)?$`)

// RestartOnMatches reports whether a restart_on entry names output: the
// path itself, or a directory holding it.
func RestartOnMatches(entry, output string) bool {
	if strings.HasSuffix(entry, "/") {
		return strings.HasPrefix(output, entry)
	}
	return entry == output
}

// DockerState is one place the program keeps state. Written as a bare
// string it is the container path, kept in a directory of the instance's
// directory.
type DockerState struct {
	Target string `yaml:"target"`
	// Named keeps it in a named volume rather than a directory.
	Named bool `yaml:"named"`
}

func (s *DockerState) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		s.Target = n.Value
		return nil
	}
	type plain DockerState
	return n.Decode((*plain)(s))
}

// UnmarshalYAML distinguishes an omitted command or compose_storage from a
// YAML null.
func (d *Docker) UnmarshalYAML(decode func(any) error) error {
	type fields Docker
	if err := decode((*fields)(d)); err != nil {
		return err
	}
	if d.ComposeStorage == nil {
		var keys map[string]yaml.Node
		if err := decode(&keys); err != nil {
			return err
		}
		if _, set := keys["compose_storage"]; set {
			return errComposeStorage
		}
	}
	if d.Command == nil {
		return argv.RejectNull(decode)
	}
	return nil
}

var errComposeStorage = errors.New("compose_storage: external is required; write external: [] when all storage is inside the instance")

func loadDocker(path string) (*Docker, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	var d Docker
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	dec.KnownFields(true)
	if err := dec.Decode(&d); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	if err := d.check(); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	return &d, nil
}

// MountOf is the mount an output is placed in: the one whose directory
// holds it, or "" for none.
func (d Docker) MountOf(output string) string {
	for name := range d.Mounts {
		if strings.HasPrefix(output, name+"/") {
			return name
		}
	}
	return ""
}

// RuntimeOutput reports whether a declared runtime directory contains output.
func (d Docker) RuntimeOutput(output string) bool {
	for _, root := range d.Runtime {
		if strings.HasPrefix(output, root+"/") {
			return true
		}
	}
	return false
}

func (d Docker) check() error {
	if err := d.checkAssets(); err != nil {
		return err
	}
	if err := d.checkRuntime(); err != nil {
		return err
	}
	if len(d.Reload) > 0 && len(d.RestartOn) > 0 {
		return errors.New("reload and restart_on exclude each other: a program either rereads its configuration on reload or is restarted")
	}
	for _, e := range d.RestartOn {
		if err := CheckOutput(strings.TrimSuffix(e, "/")); err != nil {
			return fmt.Errorf("restart_on %q: %w", e, err)
		}
	}
	for i, a := range d.Check {
		if a == "" {
			return fmt.Errorf("check[%d] is empty", i)
		}
	}
	if len(d.RestartOn) > 0 && d.OneShot {
		return errors.New("restart_on with oneshot: nothing runs, so nothing is restarted")
	}
	for name, t := range d.Ports {
		switch t {
		case TransportTCP, TransportUDP, TransportBoth:
		default:
			return fmt.Errorf("ports.%s: %q is not tcp, udp or both", name, t)
		}
	}
	if err := d.checkFilesAndMounts(); err != nil {
		return err
	}
	for _, script := range []struct{ key, name string }{{"setup", d.Setup}, {"teardown", d.Teardown}, {"compose", d.Compose}} {
		if script.name == "" {
			continue
		}
		if f, ok := d.Files[script.name]; ok && (f.Target != "" || f.EnvFile || f.Host != "") {
			return fmt.Errorf("%s: %s is placed elsewhere; it is used from the instance's directory", script.key, script.name)
		}
	}
	if d.ComposeStorage != nil {
		if d.Compose == "" {
			return errors.New("compose_storage is only for a service that writes its own compose; mark a volume external: true instead")
		}
		if d.ComposeStorage.External == nil {
			return errComposeStorage
		}
	}
	if d.Compose != "" {
		if err := d.checkCompose(); err != nil {
			return err
		}
	} else if d.OneShot || d.Teardown != "" {
		return errors.New("oneshot and teardown are only for a service that writes its own compose")
	}
	if d.Setup != "" {
		if f, ok := d.Files[d.Setup]; ok && (f.Target != "" || f.EnvFile || f.Host != "") {
			return fmt.Errorf("setup: %s is placed elsewhere; it runs from the instance's directory", d.Setup)
		}
		if m := d.MountOf(d.Setup); m != "" {
			return fmt.Errorf("setup: %s is in mounts.%s; it runs from the instance's directory", d.Setup, m)
		}
	}
	if err := d.checkState(); err != nil {
		return err
	}
	for key := range d.Privileges {
		if !slices.Contains(Privileges, key) {
			return fmt.Errorf("privileges.%s: not one of %s", key, strings.Join(Privileges, ", "))
		}
	}
	return CheckDeploy("defaults", d.Defaults)
}

// checkRuntime checks the output directories placed in the runtime tree.
func (d Docker) checkRuntime() error {
	for _, root := range d.Runtime {
		if err := CheckOutput(root); err != nil {
			return err
		}
	}
	for _, script := range []string{d.Setup, d.Teardown, d.Compose} {
		if d.RuntimeOutput(script) {
			return fmt.Errorf("runtime: management file %q belongs at instance root", script)
		}
	}
	for name, file := range d.Files {
		if d.RuntimeOutput(name) && file.Host != "" {
			return fmt.Errorf("runtime: external file %q", name)
		}
	}
	return nil
}

func (d Docker) checkState() error {
	for name, s := range d.State {
		if err := CheckOutput(name); err != nil {
			return fmt.Errorf("state.%s: %w", name, err)
		}
		if strings.Contains(name, "/") {
			return fmt.Errorf("state.%s: expected a single name", name)
		}
		if s.Target == "" {
			return fmt.Errorf("state.%s: target is required", name)
		}
		for mount := range d.Mounts {
			if mount == name || strings.HasPrefix(mount, name+"/") {
				return fmt.Errorf("state.%s: mounts.%s is inside it; the two share the instance's directory", name, mount)
			}
		}
	}
	return nil
}

func (d Docker) checkFilesAndMounts() error {
	for name, f := range d.Files {
		n := 0
		for _, set := range []bool{f.Target != "", f.EnvFile, f.Host != ""} {
			if set {
				n++
			}
		}
		if n > 1 {
			return fmt.Errorf("files.%s: target, env_file and host exclude each other", name)
		}
		if f.External && f.Host == "" {
			return fmt.Errorf("files.%s: external is only for a file with host", name)
		}
		if m := d.MountOf(name); n == 1 && m != "" {
			return fmt.Errorf("files.%s: in mount %s, and placed elsewhere too", name, m)
		}
	}
	for name, m := range d.Mounts {
		if err := CheckOutput(name); err != nil {
			return fmt.Errorf("mounts.%s: %w", name, err)
		}
		if m.Target == "" {
			return fmt.Errorf("mounts.%s: target is required", name)
		}
		if m.Owner != "" && !ownerForm.MatchString(m.Owner) {
			return fmt.Errorf("mounts.%s: owner %q is not a numeric uid or uid:gid", name, m.Owner)
		}
		for other := range d.Mounts {
			if strings.HasPrefix(name, other+"/") {
				return fmt.Errorf("mounts.%s: inside mounts.%s; one directory is one mount", name, other)
			}
		}
	}
	return nil
}

// checkCompose refuses, beside Compose, whatever would have been written into
// a generated compose file: with the service's own, it would be ignored.
func (d Docker) checkCompose() error {
	var set []string
	for key, on := range map[string]bool{
		"assets": len(d.Assets) > 0, "ports": len(d.Ports) > 0, "mounts": len(d.Mounts) > 0, "state": len(d.State) > 0,
		"volumes": len(d.Volumes) > 0, "environment": len(d.Environment) > 0,
		"privileges": len(d.Privileges) > 0, "reload": len(d.Reload) > 0,
		"command": d.Command != nil, "restart_on": len(d.RestartOn) > 0, "check": len(d.Check) > 0,
	} {
		if on {
			set = append(set, key)
		}
	}
	for name, f := range d.Files {
		if f.Target != "" || f.EnvFile {
			set = append(set, "files."+name+" target or env_file")
		}
	}
	for key := range d.Defaults {
		if key != "dir" {
			set = append(set, "defaults."+key)
		}
	}
	if len(set) == 0 {
		return nil
	}
	slices.Sort(set)
	return fmt.Errorf("compose: the service writes its own compose file, so %s would be ignored", strings.Join(set, ", "))
}

// CheckDeploy refuses what an instance's `deploy`, or a service's docker
// defaults, may not hold: a key not in DeployKeys, or invalid logging
// settings. Logging is literal, so it is checked here, before anything
// renders.
func CheckDeploy(where string, m map[string]any) error {
	if value, set := m["logging"]; set {
		if _, err := logging.Parse(value); err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
	}
	var bad []string
	for key := range m {
		if !slices.Contains(DeployKeys, key) {
			bad = append(bad, key)
		}
	}
	if len(bad) == 0 {
		return nil
	}
	slices.Sort(bad)
	return fmt.Errorf("%s: unknown %s; a container's deploy takes %s", where, strings.Join(bad, ", "), strings.Join(DeployKeys, ", "))
}

func (d Docker) checkAssets() error {
	if err := releaseasset.CheckDeclarations(d.Assets); err != nil {
		return err
	}
	for _, a := range d.Assets {
		mount, ok := d.Mounts[a.Destination]
		if err := a.CheckMount(ok, !mount.Writable); err != nil {
			return err
		}
		for state := range d.State {
			if Encloses(state, a.Destination) || Encloses(a.Destination, state) {
				return fmt.Errorf("asset %q overlaps state %q", a.Name, state)
			}
		}
	}
	return nil
}

// HasAssetMount reports whether a mount is supplied by an archive.
func (d Docker) HasAssetMount(name string) bool {
	return slices.ContainsFunc(d.Assets, func(a releaseasset.ReleaseAsset) bool { return a.Destination == name })
}
