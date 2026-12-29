// Package bundle defines the manifest schema shared by export and
// deployment: plain values and their YAML encoding. The schema is independent of the inventory.
package bundle

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/d0u9/rhumb/internal/argv"
	"github.com/d0u9/rhumb/internal/deepcopy"
	"github.com/d0u9/rhumb/internal/hostprogram"
	"github.com/d0u9/rhumb/internal/limits"
	"github.com/d0u9/rhumb/internal/logging"
	"github.com/d0u9/rhumb/internal/privilege"
	"github.com/d0u9/rhumb/internal/releaseasset"
	"github.com/d0u9/rhumb/internal/runmode"
	"github.com/d0u9/rhumb/internal/schedule"
)

// ManifestFile is the file an exported instance describes itself in.
const ManifestFile = "manifest.yaml"

// Schema is the version of the manifest's shape. A manifest of another
// schema is refused rather than guessed at.
const Schema = 1

// Manifest is the complete contract between an export and its deployment.
type Manifest struct {
	Schema   int    `yaml:"schema"`
	Node     string `yaml:"node"`
	Instance string `yaml:"instance"`
	Service  string `yaml:"service"`
	Runtime  string `yaml:"runtime"`
	// Platform is the target machine's GOOS/GOARCH, when specified.
	Platform string `yaml:"platform,omitempty"`
	// ServiceManager is what runs the machine's services, when its node
	// says; otherwise its platform's default.
	ServiceManager string `yaml:"service_manager,omitempty"`
	// Download selects when a release is downloaded.
	Download string `yaml:"download,omitempty"`
	// Profile is the device profile whose program this is, and Routes the
	// routes it was rendered with: its upstreams, each an outbound.
	Profile string   `yaml:"profile,omitempty"`
	Routes  []string `yaml:"routes,omitempty"`
	// Dir is where a host instance is installed on the machine.
	Dir      string    `yaml:"dir,omitempty"`
	Files    []File    `yaml:"files"`
	Ports    []Port    `yaml:"ports,omitempty"`
	Networks []Network `yaml:"networks,omitempty"`
	// NetworkOf is whose network a container uses: "" for its own, or platform.NodeNetwork
	// for its node's, on which it joins no other and publishes nothing.
	NetworkOf string `yaml:"network_of,omitempty"`
	// Gateways is the container networks at whose gateway a container on its
	// node's network listens. It joins none, and each has to be there first.
	Gateways []Network `yaml:"gateways,omitempty"`
	// NodeGateway is the address at which a container with a network of its own
	// dials a program on its node's: the gateway of a container network it joins.
	NodeGateway string `yaml:"node_gateway,omitempty"`
	// Memberships is the networks outside the node this container is itself
	// a member of.
	Memberships []Membership       `yaml:"memberships,omitempty"`
	Accounts    map[string]Account `yaml:"accounts,omitempty"`
	// DirRoot is the directory of the node that Dir is in, one for each service,
	// when the instance writes none of its own.
	DirRoot string `yaml:"dir_root,omitempty"`
	// Commands is where ctl link puts commands; see inventory.Dirs.
	Commands string `yaml:"commands,omitempty"`
	// Account is the one of Accounts a host program runs as. Without it, that is
	// whoever installs it.
	Account string `yaml:"account,omitempty"`
	// Limits is what the whole program may use at most, the service's
	// defaults already merged in. A build refuses one it cannot enforce.
	Limits *limits.Limits `yaml:"limits,omitempty"`
	// Mode is when the program starts and whether it is started again, the
	// instance's own laid over its service's. A build refuses one it cannot
	// keep.
	runmode.Mode `yaml:",inline"`
	// Privileges are what the program may do beyond an ordinary user's rights.
	// A build refuses what it cannot give.
	privilege.Privileges `yaml:",inline"`
	// Schedule is when a program runs that does not keep running.
	Schedule *schedule.Schedule `yaml:"schedule,omitempty"`
	// Host is how the program of a host instance is fetched and started,
	// from the host section of its service's deploy.yaml.
	Host *hostprogram.Service `yaml:"host,omitempty"`
	// Container is how a containerised instance is started, when its
	// service's deploy.yaml has a container section.
	Container *Container `yaml:"container,omitempty"`
}

// Clone is one deep copy of m, for a stage that needs a modified manifest.
func (m Manifest) Clone() Manifest { return deepcopy.Of(m) }

// File describes one rendered configuration or executable file.
type File struct {
	Path       string `yaml:"path"`
	Executable bool   `yaml:"executable,omitempty"`
	// Place is where a container's file is installed: relative to the
	// container's dir, or an absolute path on the machine. Empty with Mode
	// set means the file is not installed.
	Place string `yaml:"place,omitempty"`
	Mode  string `yaml:"mode,omitempty"`
	// External marks a place outside the instance's runtime directory by
	// design. Storage checks skip it; placing the file is unchanged.
	External bool `yaml:"external,omitempty"`
}

// Port is a listener and its derived host publication.
type Port struct {
	Name      string   `yaml:"name"`
	Port      int      `yaml:"port"`
	Bind      []string `yaml:"bind"`
	HostPort  int      `yaml:"host_port,omitempty"`
	Published string   `yaml:"published,omitempty"`
	Transport string   `yaml:"transport,omitempty"`
}

// Network is one container network joined by an instance.
type Network struct {
	Name    string `yaml:"name"`
	Subnet  string `yaml:"subnet"`
	Gateway string `yaml:"gateway,omitempty"`
	Address string `yaml:"address,omitempty"`
}

// Membership is a network a container has an address of its own on, reached
// through Parent, a device of the machine.
type Membership struct {
	Network string `yaml:"network"`
	Subnet  string `yaml:"subnet"`
	Gateway string `yaml:"gateway"`
	Parent  string `yaml:"parent"`
	IP      string `yaml:"ip"`
	MAC     string `yaml:"mac"`
	// IPv6 enables IPv6 on this network's interface of the container.
	IPv6 bool `yaml:"ipv6,omitempty"`
}

// Account is a node's POSIX account, using numeric owners.
type Account struct {
	UID   int    `yaml:"uid"`
	GID   int    `yaml:"gid"`
	Group string `yaml:"group"`
}

// RuntimeDir holds instance-owned runtime files for host and Compose deployments.
const RuntimeDir = "mnt"

// RuntimePath maps a logical output to a slash-separated instance path.
func RuntimePath(name string) string { return path.Join(RuntimeDir, name) }

// PlaceOf is the machine path f is installed at, or empty when it is not installed.
func (c *Container) PlaceOf(f File) string {
	if f.Place == "" || path.IsAbs(f.Place) {
		return f.Place
	}
	return path.Join(c.Dir, f.Place)
}

// InRuntime reports whether source lies in the container's runtime
// directory, <dir>/mnt, or is that directory.
func (c *Container) InRuntime(source string) bool {
	root, s := path.Join(c.Dir, RuntimeDir), path.Clean(source)
	return s == root || strings.HasPrefix(s, root+"/")
}

// Container is how a containerised instance is started, resolved
// from its service's deploy.yaml and its own `deploy`: everything the
// deployment tool needs to write the compose file and install the files,
// with no expression left in it.
type Container struct {
	Assets []releaseasset.ReleaseAsset `yaml:"assets,omitempty" json:"Assets,omitempty"`
	// Entrypoint is nil to inherit the image's program. With one, the image
	// command is not inherited either.
	Entrypoint argv.Program `yaml:"entrypoint,omitempty" json:"Entrypoint,omitempty"`
	// Command is nil to inherit the image command. An empty list clears it.
	Command *argv.List `yaml:"command,omitempty" json:"Command,omitempty"`
	// Dir is the instance's directory on the machine, and the compose
	// project's: its name is the project's name.
	Dir         string            `yaml:"dir"`
	Name        string            `yaml:"name"`
	Hostname    string            `yaml:"hostname"`
	Image       string            `yaml:"image"`
	Logging     *logging.Logging  `yaml:"logging,omitempty" json:"Logging,omitempty"`
	User        string            `yaml:"user,omitempty"`
	DNS         []string          `yaml:"dns,omitempty"`
	EnvFiles    []string          `yaml:"env_files,omitempty"`
	Environment map[string]string `yaml:"environment,omitempty"`
	Mounts      []Mount           `yaml:"mounts,omitempty"`
	// Volumes are named volumes, by name, to the container path.
	Volumes    map[string]string    `yaml:"volumes,omitempty"`
	Privileges *privilege.Container `yaml:"privileges,omitempty"`
	// Superuser is why the program may be the container's superuser, or gain
	// rights as it runs. Empty, it may do neither.
	Superuser string   `yaml:"superuser,omitempty" json:"Superuser,omitempty"`
	Reload    []string `yaml:"reload,omitempty"`
	RestartOn []string `yaml:"restart_on,omitempty"`
	// Check runs in a throwaway container before install replaces files.
	Check []string `yaml:"check,omitempty"`
	Setup string   `yaml:"setup,omitempty"`
	// Compose names the rendered file that is the compose file, when the
	// service writes its own; the fields above it are then empty but Dir.
	Compose string `yaml:"compose,omitempty"`
	// ComposeStorage is set when the service reviewed the storage of
	// Compose. Without it, storage checks report the file as unknown.
	ComposeStorage *ComposeStorage `yaml:"compose_storage,omitempty" json:"ComposeStorage,omitempty"`
	// Run names the script a schedule runs, beside Compose.
	Run      string `yaml:"run,omitempty" json:"Run,omitempty"`
	Teardown string `yaml:"teardown,omitempty"`
}

// UnmarshalYAML enforces the same entrypoint and command rules on a standalone manifest.
func (c *Container) UnmarshalYAML(decode func(any) error) error {
	type fields Container
	if err := decode((*fields)(c)); err != nil {
		return err
	}
	if err := argv.RejectNull(decode, "entrypoint", "command"); err != nil {
		return err
	}
	if c.Compose != "" && (c.Entrypoint != nil || c.Command != nil) {
		return errors.New("entrypoint and command cannot appear beside compose")
	}
	return nil
}

// NoNewPrivileges reports whether m's program may not gain rights as it runs: what the service
// writes, and in a container also when nothing says why it may be the superuser.
func (m Manifest) NoNewPrivileges() bool {
	return m.Fixed() || m.Container != nil && m.Container.Superuser == ""
}

// ComposeStorage is what a service declares about the storage of its own
// compose file.
type ComposeStorage struct {
	// External is the absolute, clean machine paths outside the instance's
	// runtime directory that the file mounts by design. An empty list, which
	// is written out, says there are none.
	External []string `yaml:"external"`
}

// Mount is one bind mount. Create marks a directory of the
// instance's own that the deployment creates; any other source must already
// be there, since creating a mount point on a machine whose disk is not
// mounted writes to the wrong disk.
type Mount struct {
	Source      string `yaml:"source"`
	Target      string `yaml:"target"`
	ReadOnly    bool   `yaml:"ro,omitempty"`
	Propagation string `yaml:"propagation,omitempty"`
	Create      bool   `yaml:"create,omitempty"`
	// External marks a source outside the instance's runtime directory by
	// design, such as a share other programs use too. Storage checks skip it.
	External bool `yaml:"external,omitempty" json:"External,omitempty"`
	// AllowEmpty marks an output directory that may have no files to
	// place. It still belongs in the staged configuration and at install.
	// Its json omitempty keeps it out of a mount that cannot be empty, as
	// the yaml one does, so reports of existing mounts read as before.
	AllowEmpty bool `yaml:"allow_empty,omitempty" json:"AllowEmpty,omitempty"`
	// State marks what the program keeps between runs, as its definition
	// declares it. The bundle puts nothing there.
	State bool `yaml:"state,omitempty" json:"State,omitempty"`
	// Mode is a created directory's permission bits, when not the
	// default.
	Mode string `yaml:"mode,omitempty"`
	// FileMode is the mode applied to files acquired from a release asset.
	FileMode string `yaml:"file_mode,omitempty" json:"FileMode,omitempty"`
	// Owner is the uid or uid:gid a created directory and its files
	// belong to.
	Owner string `yaml:"owner,omitempty"`
}

// Read reads the manifest of the exported instance in dir.
func Read(dir string) (Manifest, error) {
	var m Manifest
	data, err := os.ReadFile(filepath.Join(dir, ManifestFile))
	if err != nil {
		return m, err
	}
	return Parse(data)
}

// Parse reads a manifest from its bytes.
func Parse(data []byte) (Manifest, error) {
	var m Manifest
	err := yaml.Unmarshal(data, &m)
	if err == nil && m.Container != nil {
		if check := m.Container.Privileges.Check(); errors.Is(check, privilege.ErrMoved) {
			err = check
		}
	}
	if errors.Is(err, privilege.ErrMoved) {
		return m, fmt.Errorf("%s: %w; then export it again", ManifestFile, err)
	}
	if err != nil {
		return m, fmt.Errorf("%s: %w", ManifestFile, err)
	}
	var old struct {
		Host struct {
			Schedule     string   `yaml:"schedule"`
			Capabilities []string `yaml:"capabilities"`
		} `yaml:"host"`
	}
	if yaml.Unmarshal(data, &old) == nil {
		if old.Host.Schedule != "" {
			return m, fmt.Errorf("%s: %w; then export it again", ManifestFile, hostprogram.ErrOldSchedule)
		}
		if len(old.Host.Capabilities) > 0 {
			return m, fmt.Errorf("%s: %w; then export it again", ManifestFile, hostprogram.ErrOldCapabilities)
		}
	}
	if m.Schema != Schema {
		return m, fmt.Errorf("%s: schema %d, this build reads %d", ManifestFile, m.Schema, Schema)
	}
	if m.Node == "" || m.Instance == "" || m.Service == "" {
		return m, fmt.Errorf("%s: node, instance and service are required", ManifestFile)
	}
	return m, nil
}

// Check returns why no platform could run the program as the manifest says: kept
// running or on its schedule, with its rights, as its account.
func (m Manifest) Check() error {
	if err := cmp.Or(m.Mode.Check(), m.Privileges.Check()); err != nil {
		return err
	}
	if c := m.Container; c != nil {
		if err := cmp.Or(c.Privileges.Check(), privilege.CheckSuperuser(c.Superuser, m.Privileges)); err != nil {
			return err
		}
		if err := m.Schedule.CheckContainer(c.Compose, c.Run, c.Setup); err != nil {
			return err
		}
	}
	if _, ok := m.Accounts[m.Account]; m.Account != "" && !ok {
		return fmt.Errorf("account %q is not among accounts", m.Account)
	}
	if m.Schedule == nil {
		return nil
	}
	if err := cmp.Or(m.Schedule.Check(), m.Mode.CheckScheduled()); err != nil || m.Host == nil {
		return err
	}
	return m.Host.CheckScheduled()
}

// Encode writes a manifest using the export's two-space YAML indentation.
func Encode(m Manifest) ([]byte, error) {
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(m); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
