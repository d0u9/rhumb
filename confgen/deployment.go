package confgen

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/d0u9/rhumb/internal/argv"
	"github.com/d0u9/rhumb/internal/hostprogram"
	"github.com/d0u9/rhumb/internal/logging"
	"github.com/d0u9/rhumb/internal/privilege"
	"github.com/d0u9/rhumb/internal/releaseasset"
	"github.com/d0u9/rhumb/internal/runmode"
	"github.com/d0u9/rhumb/internal/schedule"
)

// DeployFilename is a service's description of how its program is deployed:
// what holds for the program wherever it runs, and a section for each way of
// running it. It is data, not a template: the deployment tool writes the
// compose file, the unit and the plist from it, so every service is started the
// same way. Only a string value may hold an expression, and it is rendered with
// the instance's view.
const DeployFilename = "deploy.yaml"

// oldDockerFilename held a container's part before DeployFilename, and is
// refused with where its fields went.
const oldDockerFilename = "docker.yaml"

var errOldDocker = errors.New(oldDockerFilename + " is no longer read; move it to " + DeployFilename +
	": ports and assets to the top level, each file with env_file: true to the top-level list env_files, " +
	"oneshot: true to start: manual at the top level, defaults.restart to the top-level restart, " +
	"which is always when left out, and every other field, unchanged, under container")

// Deployment is a service's DeployFilename.
type Deployment struct {
	Shared
	// Host is how it runs as a process of the machine, and Container how it
	// runs in one. A nil one is not written, and at least one is.
	Host      *hostprogram.Section
	Container *Container
}

// Shared is what means the same however the program runs.
type Shared struct {
	// Mode is when the program starts on its own and whether it is started
	// again. An instance's deploy is laid over it.
	runmode.Mode `yaml:",inline"`
	// Privileges are what the program may do beyond an ordinary user's rights.
	privilege.Privileges `yaml:",inline"`
	// Schedule is when the program runs, for one that does its work and ends.
	// Nil, it keeps running. An instance's own replaces it whole.
	Schedule *schedule.Schedule `yaml:"schedule"`
	// Ports gives each port the service listens on its transport. A
	// container's port that this does not name is refused at render.
	Ports map[string]string `yaml:"ports"`
	// EnvFiles are the rendered files that hold the program's environment
	// as KEY=VALUE lines, in the order they are read.
	EnvFiles []string `yaml:"env_files"`
	// Assets are release archives that bring configuration.
	Assets []releaseasset.ReleaseAsset `yaml:"assets"`
}

// Transports a port may declare in DeployFilename.
const (
	TransportTCP  = "tcp"
	TransportUDP  = "udp"
	TransportBoth = "both"
)

// DeployKeys are the keys an instance's `deploy` may write for a service
// with a container section, and what the service's own `defaults` may
// set. The set is fixed: the deployment tool reads every one, so a key it
// does not know is a typo rather than something a template might read. The keys
// of RunKeys are an instance's alone: a service writes them at the top level.
var DeployKeys = append([]string{"image", "logging", "dir", "container_name", "hostname", "account", "dns", "volumes"}, RunKeys...)

// RunKeys are the keys that say when a program runs and how it is kept running.
var RunKeys = append(runmode.Keys(), schedule.Key)

// CheckRun returns what is wrong with the RunKeys of a deploy, or nil.
func CheckRun(deploy map[string]any) error {
	if _, err := runmode.Of(deploy); err != nil {
		return err
	}
	_, err := schedule.Of(deploy)
	return err
}

// WrittenDir is the directory an instance is installed in, as the files write it:
// its `deploy`'s dir, else the defaults', else fallback, the one its node gives. It is the one
// place that decides which; an expression in it is not rendered.
func (d Container) WrittenDir(fallback string, deploy map[string]any) (string, error) {
	value, written := deploy["dir"]
	if !written {
		value = d.Defaults["dir"]
	}
	dir, ok := value.(string)
	if !ok && value != nil {
		return "", fmt.Errorf("deploy dir: %v is not a string", value)
	}
	return cmp.Or(dir, fallback), nil
}

// Transports is every transport a port listens on: both when its service says
// both, and otherwise protocol, what the port itself says.
func (d Shared) Transports(port, protocol string) []string {
	if d.Ports[port] == TransportBoth {
		return []string{TransportTCP, TransportUDP}
	}
	return []string{protocol}
}

// Container is the container section of DeployFilename: the image, where the
// container reads each rendered file, what state it keeps.
type Container struct {
	// Shared is the file's own top level, filled as it is loaded.
	Shared `yaml:"-"`
	// Entrypoint replaces the program the image starts, and with it the image's
	// default arguments.
	Entrypoint argv.Program `yaml:"entrypoint"`
	// Command replaces the image's default arguments.
	Command argv.List `yaml:"command"`
	// Files says where each rendered file goes, by output name. A file not
	// named here is still installed, into the instance's directory.
	Files map[string]ContainerFile `yaml:"files"`
	// Runtime lists logical output directories carried inside the runtime tree.
	Runtime []string `yaml:"runtime"`
	// Mounts are directories of the instance's directory mounted into the
	// container, by their path there, which is their path among the
	// service's outputs: a mount holds every output below it.
	Mounts map[string]ContainerMount `yaml:"mounts"`
	// State is what the program keeps between runs, by name: a directory
	// of the instance's directory, or a named volume. Reinstalling leaves
	// it alone.
	State map[string]ContainerState `yaml:"state"`
	// Volumes are machine paths every instance mounts, in the shape of an
	// instance's deploy.volumes, which are added after them. A source that
	// renders empty drops its entry.
	Volumes []map[string]any `yaml:"volumes"`
	// Environment is set in the container as written.
	Environment map[string]string `yaml:"environment"`
	// Privileges are what only a container can be given.
	Privileges *privilege.Container `yaml:"privileges"`
	// Superuser is why the program may be the container's superuser, or gain
	// rights as it runs. Empty, it may do neither.
	Superuser string `yaml:"superuser"`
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
	// file itself says is the service's. With it, only Files, Setup, Run,
	// Teardown, ComposeStorage and a `dir` default may be written, and of the
	// shared fields start: manual, which says that installing does not bring
	// the project up.
	Compose string `yaml:"compose"`
	// ComposeStorage says the storage of Compose has been reviewed. Nil
	// when the service does not say so.
	ComposeStorage *ComposeStorage `yaml:"compose_storage"`
	// Run names a rendered file, a shell script, run from the instance's
	// directory at each time of the schedule, with RUNTIME as Setup has it. It
	// goes with a schedule of a service that writes its own compose file, whose
	// containers only it knows how to run.
	Run string `yaml:"run"`
	// Teardown names a rendered file, a shell script, run from the
	// instance's directory before its containers are stopped on uninstall:
	// the undoing of what Setup did outside the project.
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

// ContainerFile is where one rendered file goes.
type ContainerFile struct {
	// Target mounts the file alone at this path in the container.
	Target string `yaml:"target"`
	// Host copies the file into this directory of the machine, outside the
	// instance's directory, and mounts nothing.
	Host string `yaml:"host"`
	// External says the file is outside the instance's runtime directory by
	// design, so storage checks do not report it. Only with Host.
	External bool `yaml:"external"`
	// Mode is the file's permission bits, 0644 unless written. One of
	// env_files is 0600, since only the runtime reads it.
	Mode string `yaml:"mode"`
}

// ContainerMount is one directory of rendered files mounted into the
// container.
type ContainerMount struct {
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

// ContainerState is one place the program keeps state. Written as a bare
// string it is the container path, kept in a directory of the instance's
// directory.
type ContainerState struct {
	Target string `yaml:"target"`
	// Named keeps it in a named volume rather than a directory.
	Named bool `yaml:"named"`
}

func (s *ContainerState) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		s.Target = n.Value
		return nil
	}
	type plain ContainerState
	return n.Decode((*plain)(s))
}

// UnmarshalYAML distinguishes an omitted entrypoint, command or compose_storage
// from a YAML null.
func (d *Container) UnmarshalYAML(decode func(any) error) error {
	type fields Container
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
	return argv.RejectNull(decode, "entrypoint", "command")
}

var errComposeStorage = errors.New("compose_storage: external is required; write external: [] when all storage is inside the instance")

// deployFile is DeployFilename as it is written.
type deployFile struct {
	Shared    `yaml:",inline"`
	Host      *hostprogram.Section `yaml:"host"`
	Container *Container           `yaml:"container"`
}

// rejectEmptySections refuses a section, or a right, with nothing after its key,
// which would read as one that is not written.
func rejectEmptySections(data []byte) error {
	var keys map[string]yaml.Node
	if yaml.Unmarshal(data, &keys) != nil {
		return nil // decoding the file says what is wrong.
	}
	for _, name := range append([]string{"host", "container", schedule.Key}, privilege.Keys()...) {
		if n, written := keys[name]; written && n.Tag == "!!null" {
			return fmt.Errorf("%s: is empty; write what it holds, or leave it out", name)
		}
	}
	return nil
}

// rejectOldHost refuses the fields a host section had of its own.
func rejectOldHost(data []byte) error {
	var file struct {
		Host map[string]yaml.Node `yaml:"host"`
	}
	if yaml.Unmarshal(data, &file) != nil {
		return nil // decoding the file says what is wrong.
	}
	if _, written := file.Host["schedule"]; written {
		return hostprogram.ErrOldSchedule
	}
	if _, written := file.Host["capabilities"]; written {
		return hostprogram.ErrOldCapabilities
	}
	return nil
}

// rejectEmptyPlatforms refuses what a platform would replace with nothing to
// replace it: decoded, it reads as one that is not written.
func rejectEmptyPlatforms(data []byte) error {
	var file struct {
		Host struct {
			Platforms map[string]map[string]yaml.Node `yaml:"platforms"`
		} `yaml:"host"`
	}
	if yaml.Unmarshal(data, &file) != nil {
		return nil // decoding the file says what is wrong.
	}
	for _, name := range slices.Sorted(maps.Keys(file.Host.Platforms)) {
		fields := file.Host.Platforms[name]
		if len(fields) == 0 {
			return fmt.Errorf("host.platforms.%s: replaces nothing; write fields of host in it, or leave it out", name)
		}
		for _, field := range slices.Sorted(maps.Keys(fields)) {
			n := fields[field]
			if n.Tag == "!!null" || (field == "hooks" || field == "binary") && len(n.Content) == 0 {
				return fmt.Errorf("host.platforms.%s.%s: is empty; to have none there write [] for a list, {} for packages or self_signed, and {start: []} for hooks", name, field)
			}
		}
	}
	return nil
}

// rejectNoReason refuses a superuser that holds no text: decoded, an empty one
// reads as one that is not written, and true as a reason.
func rejectNoReason(data []byte) error {
	var file struct {
		Container map[string]yaml.Node `yaml:"container"`
	}
	if yaml.Unmarshal(data, &file) != nil {
		return nil // decoding the file says what is wrong.
	}
	if n, written := file.Container["superuser"]; written && (n.ShortTag() != "!!str" || n.Value == "") {
		return errors.New("container: " + privilege.NoReason)
	}
	return nil
}

func loadDeployment(path string) (*Deployment, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	if err := cmp.Or(rejectEmptySections(data), rejectOldHost(data), rejectEmptyPlatforms(data), rejectNoReason(data)); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	var file deployFile
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&file); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	d := Deployment{Shared: file.Shared, Host: file.Host, Container: file.Container}
	if d.Container != nil {
		d.Container.Shared = d.Shared
	}
	if err := d.check(); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	return &d, nil
}

func (d Deployment) check() error {
	if d.Host == nil && d.Container == nil {
		return errors.New("write a host section, a container section or both; an empty one is {}")
	}
	if err := cmp.Or(d.Mode.Check(), d.Shared.Privileges.Check()); err != nil {
		return err
	}
	if err := d.CheckRunOf(nil, false); err != nil {
		return err
	}
	for name, t := range d.Ports {
		switch t {
		case TransportTCP, TransportUDP, TransportBoth:
		default:
			return fmt.Errorf("ports.%s: %q is not tcp, udp or both", name, t)
		}
	}
	for i, name := range d.EnvFiles {
		if err := CheckOutput(name); err != nil {
			return fmt.Errorf("env_files: %w", err)
		}
		if slices.Contains(d.EnvFiles[:i], name) {
			return fmt.Errorf("env_files: %s is listed twice", name)
		}
	}
	if d.Container != nil {
		if err := d.Container.check(d.Host != nil); err != nil {
			return fmt.Errorf("container: %w", err)
		}
	}
	return d.checkHost()
}

// RunOf is how a program with deploy is kept running, and when it runs if it does
// not: deploy laid over what its service writes. A schedule is replaced whole.
func (d Shared) RunOf(deploy map[string]any) (runmode.Mode, *schedule.Schedule, error) {
	own, err := runmode.Of(deploy)
	if err != nil {
		return own, nil, err
	}
	times, err := schedule.Of(deploy)
	return own.Over(d.Mode), cmp.Or(times, d.Schedule), err
}

// CheckRunOf returns why a program with deploy cannot run as it and its service
// say together, or nil. container says that it runs in one.
func (d Deployment) CheckRunOf(deploy map[string]any, container bool) error {
	mode, times, err := d.RunOf(deploy)
	if err != nil {
		return err
	}
	if container && d.Container != nil {
		if err := times.CheckContainer(d.Container.Compose, d.Container.Run, d.Container.Setup); err != nil {
			return err
		}
	}
	if times == nil {
		return nil
	}
	if err := cmp.Or(times.Check(), mode.CheckScheduled()); err != nil {
		return err
	}
	if !container && d.Host != nil {
		return d.Host.CheckScheduled()
	}
	return nil
}

// checkHost checks the host section as it is written. What an expression in it
// becomes is checked once it is rendered.
func (d Deployment) checkHost() error {
	if d.Host == nil {
		return nil
	}
	if err := cmp.Or(d.Host.CheckWritten(), d.HostService(d.Host.Program, nil).CheckWritten()); err != nil {
		return fmt.Errorf("host: %w", err)
	}
	return nil
}

// HostService is what a manifest carries of a host program: program, the host
// section with its expressions rendered, the shared fields, and the files it
// ships.
func (d Deployment) HostService(program hostprogram.Program, ships []string) hostprogram.Service {
	return hostprogram.Service{Program: program, Assets: d.Assets, EnvFiles: d.EnvFiles, Ships: ships}
}

// MountOf is the mount an output is placed in: the one whose directory
// holds it, or "" for none.
func (d Container) MountOf(output string) string {
	for name := range d.Mounts {
		if strings.HasPrefix(output, name+"/") {
			return name
		}
	}
	return ""
}

// RuntimeOutput reports whether a declared runtime directory contains output.
func (d Container) RuntimeOutput(output string) bool {
	for _, root := range d.Runtime {
		if strings.HasPrefix(output, root+"/") {
			return true
		}
	}
	return false
}

// check takes whether a host section uses the shared fields too.
func (d Container) check(shared bool) error {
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
	if err := d.checkFilesAndMounts(); err != nil {
		return err
	}
	for _, script := range []struct{ key, name string }{{"setup", d.Setup}, {"teardown", d.Teardown}, {"run", d.Run}, {"compose", d.Compose}} {
		if script.name == "" {
			continue
		}
		if d.placed(script.name) {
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
		if err := d.checkCompose(shared); err != nil {
			return err
		}
	} else if d.Teardown != "" {
		return errors.New("teardown is only for a service that writes its own compose")
	} else if d.Run != "" {
		return errors.New("run is only for a service that writes its own compose; any other container runs its own program at the times of schedule")
	}
	if d.Setup != "" {
		if d.placed(d.Setup) {
			return fmt.Errorf("setup: %s is placed elsewhere; it runs from the instance's directory", d.Setup)
		}
		if m := d.MountOf(d.Setup); m != "" {
			return fmt.Errorf("setup: %s is in mounts.%s; it runs from the instance's directory", d.Setup, m)
		}
	}
	if err := d.checkState(); err != nil {
		return err
	}
	if err := cmp.Or(d.Privileges.Check(), privilege.CheckSuperuser(d.Superuser, d.Shared.Privileges)); err != nil {
		return err
	}
	for i, volume := range d.Volumes {
		if err := checkVolume(volume); err != nil {
			return fmt.Errorf("volumes[%d]: %w", i, err)
		}
	}
	for _, key := range RunKeys {
		if _, written := d.Defaults[key]; written {
			return fmt.Errorf("defaults.%s: write %s at the top level of the file, where it holds however the program runs", key, key)
		}
	}
	return CheckDeploy("defaults", d.Defaults)
}

// placed reports whether files or env_files put an output somewhere.
func (d Container) placed(output string) bool {
	f := d.Files[output]
	return f.Target != "" || f.Host != "" || slices.Contains(d.EnvFiles, output)
}

// checkRuntime checks the output directories placed in the runtime tree.
func (d Container) checkRuntime() error {
	for _, root := range d.Runtime {
		if err := CheckOutput(root); err != nil {
			return err
		}
	}
	for _, script := range []string{d.Setup, d.Teardown, d.Run, d.Compose} {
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

func (d Container) checkState() error {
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

func (d Container) checkFilesAndMounts() error {
	for name, f := range d.Files {
		if f.Target != "" && f.Host != "" {
			return fmt.Errorf("files.%s: target and host exclude each other", name)
		}
		if (f.Target != "" || f.Host != "") && slices.Contains(d.EnvFiles, name) {
			return fmt.Errorf("files.%s: in env_files, and placed elsewhere too", name)
		}
		if f.External && f.Host == "" {
			return fmt.Errorf("files.%s: external is only for a file with host", name)
		}
		if m := d.MountOf(name); m != "" && d.placed(name) {
			return fmt.Errorf("files.%s: in mount %s, and placed elsewhere too", name, m)
		}
	}
	for _, name := range d.EnvFiles {
		if m := d.MountOf(name); m != "" {
			return fmt.Errorf("env_files: %s is in mount %s", name, m)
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
// a generated compose file: with the service's own, it would be ignored. The
// shared fields are not, when a host section uses them.
func (d Container) checkCompose(shared bool) error {
	var set []string
	for key, on := range map[string]bool{
		"assets": len(d.Assets) > 0 && !shared, "ports": len(d.Ports) > 0 && !shared, "env_files": len(d.EnvFiles) > 0 && !shared,
		"start": d.Start != "" && !d.Manual() && !shared && d.Schedule == nil, "restart": d.Restart != "" && !shared, "stop_timeout": d.StopTimeout != "" && !shared && d.Schedule == nil, "mounts": len(d.Mounts) > 0, "state": len(d.State) > 0,
		"volumes": len(d.Volumes) > 0, "environment": len(d.Environment) > 0,
		"privileges": d.Privileges != nil, "superuser": d.Superuser != "", "reload": len(d.Reload) > 0,
		"entrypoint": d.Entrypoint != nil, "command": d.Command != nil, "restart_on": len(d.RestartOn) > 0, "check": len(d.Check) > 0,
	} {
		if on {
			set = append(set, key)
		}
	}
	if !shared {
		set = append(set, d.Shared.Privileges.Written()...)
	}
	for name, f := range d.Files {
		if f.Target != "" {
			set = append(set, "files."+name+" target")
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

// CheckDeploy refuses what an instance's `deploy`, or a service's
// container defaults, may not hold: a key not in DeployKeys, or invalid logging
// or run mode settings. Both are literal, so they are checked here, before
// anything renders.
func CheckDeploy(where string, m map[string]any) error {
	if value, set := m["logging"]; set {
		if _, err := logging.Parse(value); err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
	}
	if err := CheckRun(m); err != nil {
		return fmt.Errorf("%s: %w", where, err)
	}
	volumes, _ := m["volumes"].([]any)
	for i, v := range volumes {
		volume, _ := v.(map[string]any)
		if err := checkVolume(volume); err != nil {
			return fmt.Errorf("%s: volumes[%d]: %w", where, i, err)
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

// checkVolume returns what is wrong with a volume as written. What an expression
// becomes is checked when the instance is rendered.
func checkVolume(volume map[string]any) error {
	written, _ := volume["propagation"].(string)
	if strings.Contains(written, "{{") {
		return nil
	}
	return privilege.CheckPropagation(written)
}

func (d Container) checkAssets() error {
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
				return fmt.Errorf("asset %q overlaps state %q", a.ArchiveName(), state)
			}
		}
	}
	return nil
}

// HasAssetMount reports whether a mount is supplied by an archive.
func (d Container) HasAssetMount(name string) bool {
	return slices.ContainsFunc(d.Assets, func(a releaseasset.ReleaseAsset) bool { return a.Destination == name })
}
