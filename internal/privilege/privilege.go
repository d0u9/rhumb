// Package privilege owns what a program may do beyond an ordinary user's rights:
// what a service's deploy.yaml writes of it, however the program runs, and what
// only a container can be given. It says what is meant, never how a platform
// does it.
package privilege

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// All is the written value of drop_capabilities that takes every one away.
const All = "all"

// Privileges is what a service's deploy.yaml writes at its top level.
type Privileges struct {
	// Capabilities are what the program is given beyond what whatever runs it
	// gives every program, by the kernel's own names, such as
	// CAP_NET_BIND_SERVICE.
	Capabilities []string `yaml:"capabilities,omitempty"`
	// Drop are those it is not to have even where every program gets them.
	Drop Drop `yaml:"drop_capabilities,omitempty"`
	// New is false when neither the program nor what it starts may gain rights
	// as it runs, such as through a setuid program. Nil leaves it to whatever
	// runs the program.
	New *bool `yaml:"new_privileges,omitempty"`
}

// Keys are the names of the fields as written.
func Keys() []string { return []string{"capabilities", "drop_capabilities", "new_privileges"} }

// Drop is a list of capabilities, or All of them.
type Drop []string

// All reports whether d takes every capability away.
func (d Drop) All() bool { return len(d) == 1 && d[0] == All }

func (d *Drop) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode && n.Value == All {
		*d = Drop{All}
		return nil
	}
	var names []string
	if n.Kind != yaml.SequenceNode || n.Decode(&names) != nil || slices.Contains(names, All) {
		return fmt.Errorf("line %d: drop_capabilities is neither %s nor a list of capabilities", n.Line, All)
	}
	*d = names
	return nil
}

func (d Drop) MarshalYAML() (any, error) {
	if d.All() {
		return All, nil
	}
	return []string(d), nil
}

// Fixed reports whether the program may not gain rights as it runs.
func (p Privileges) Fixed() bool { return p.New != nil && !*p.New }

// Written is the keys p writes, in a fixed order.
func (p Privileges) Written() []string {
	var out []string
	if len(p.Capabilities) > 0 {
		out = append(out, "capabilities")
	}
	if len(p.Drop) > 0 {
		out = append(out, "drop_capabilities")
	}
	if p.New != nil {
		out = append(out, "new_privileges")
	}
	return out
}

// kernelCapabilities is every capability of capabilities(7), without its CAP_. It is
// here because a service manager goes on without one it does not know, and a wrong name
// has to be told from that before anything is built.
var kernelCapabilities = strings.Fields(`
AUDIT_CONTROL AUDIT_READ AUDIT_WRITE BLOCK_SUSPEND BPF CHECKPOINT_RESTORE CHOWN
DAC_OVERRIDE DAC_READ_SEARCH FOWNER FSETID IPC_LOCK IPC_OWNER KILL LEASE
LINUX_IMMUTABLE MAC_ADMIN MAC_OVERRIDE MKNOD NET_ADMIN NET_BIND_SERVICE NET_BROADCAST
NET_RAW PERFMON SETFCAP SETGID SETPCAP SETUID SYSLOG SYS_ADMIN SYS_BOOT SYS_CHROOT
SYS_MODULE SYS_NICE SYS_PACCT SYS_PTRACE SYS_RAWIO SYS_RESOURCE SYS_TIME
SYS_TTY_CONFIG WAKE_ALARM`)

func isCapability(name string) bool {
	short, prefixed := strings.CutPrefix(name, "CAP_")
	return prefixed && slices.Contains(kernelCapabilities, short)
}

// Check returns what is wrong with p on every platform, or nil.
func (p Privileges) Check() error {
	drop := []string(p.Drop)
	if p.Drop.All() {
		drop = nil
	}
	for _, list := range []struct {
		key   string
		names []string
	}{{"capabilities", p.Capabilities}, {"drop_capabilities", drop}} {
		if list.names != nil && len(list.names) == 0 {
			return fmt.Errorf("%s: names none; write some, or leave it out", list.key)
		}
		for i, name := range list.names {
			if !isCapability(name) {
				return fmt.Errorf("%s: %q is not the name of a capability, such as CAP_NET_BIND_SERVICE", list.key, name)
			}
			if slices.Contains(list.names[:i], name) {
				return fmt.Errorf("%s: %s is listed twice", list.key, name)
			}
		}
	}
	for _, name := range p.Capabilities {
		if slices.Contains(drop, name) {
			return fmt.Errorf("%s is in both capabilities and drop_capabilities", name)
		}
	}
	if p.New != nil && *p.New {
		return errors.New("new_privileges: write false, or leave it out: it takes a right away and gives none")
	}
	return nil
}

// NoReason is what is wrong with a superuser that does not say why.
const NoReason = "superuser: write in one line why the program needs it"

// CheckSuperuser returns what is wrong with a container whose program may be the
// superuser, or gain rights as it runs, for reason, beside its rights p; or nil. An
// empty reason is one that is not written.
func CheckSuperuser(reason string, p Privileges) error {
	switch {
	case reason == "":
		return nil
	case strings.TrimSpace(reason) == "" || strings.ContainsAny(reason, "\r\n"):
		return errors.New(NoReason)
	case !p.Drop.All():
		return errors.New("superuser: write drop_capabilities: all beside it, and under capabilities each one the program needs")
	}
	return nil
}

// Container is what a container can be given that no other program can, in the
// terms of the Compose Specification.
type Container struct {
	// Devices are /dev paths of the machine, each as SOURCE[:TARGET[:rwm]], or
	// names of the Container Device Interface.
	Devices []string `yaml:"devices,omitempty"`
	// Sysctls are kernel settings of the container's own namespaces.
	Sysctls map[string]string `yaml:"sysctls,omitempty"`
	// ReadOnly mounts the container's own filesystem read-only.
	ReadOnly bool `yaml:"read_only,omitempty"`
	// Tmpfs are filesystems in memory, each as PATH[:OPTIONS].
	Tmpfs []string `yaml:"tmpfs,omitempty"`
	// SecurityOpt changes how the runtime confines the container, each as
	// NAME=VALUE.
	SecurityOpt []string `yaml:"security_opt,omitempty"`
}

// containerKeys are the keys of a written Container.
var containerKeys = []string{"devices", "sysctls", "read_only", "tmpfs", "security_opt"}

// moved are keys of a written Container that hold for every program now.
var moved = map[string]string{
	"cap_add":  "capabilities, each name with CAP_ before it",
	"cap_drop": "drop_capabilities, as " + All + " or a list of names with CAP_ before each",
}

// ErrMoved is a key that is written at the top level of the file now.
var ErrMoved = errors.New("is no longer read")

const noNewPrivileges = "no-new-privileges"

func (c *Container) UnmarshalYAML(n *yaml.Node) error {
	var keys map[string]yaml.Node
	if err := n.Decode(&keys); err != nil {
		return err
	}
	for i := 0; i < len(n.Content); i += 2 {
		key := n.Content[i].Value
		if to, ok := moved[key]; ok {
			return fmt.Errorf("line %d: privileges.%s %w; write it at the top level of the file as %s", n.Line, key, ErrMoved, to)
		}
		if !slices.Contains(containerKeys, key) {
			return fmt.Errorf("line %d: privileges.%s: not one of %s", n.Line, key, strings.Join(containerKeys, ", "))
		}
		if value := n.Content[i+1]; value.ShortTag() == "!!null" {
			return fmt.Errorf("line %d: privileges.%s: is empty; write what it holds, or leave it out", value.Line, key)
		}
	}
	type plain Container
	return n.Decode((*plain)(c))
}

// Check returns what is wrong with c, or nil.
func (c *Container) Check() error {
	if c == nil {
		return nil
	}
	for _, d := range c.Devices {
		source, _, _ := strings.Cut(d, ":")
		if !path.IsAbs(source) && !strings.Contains(d, "=") {
			return fmt.Errorf("privileges.devices: %q is neither a path of the machine nor VENDOR/CLASS=NAME", d)
		}
	}
	for _, t := range c.Tmpfs {
		if !path.IsAbs(t) {
			return fmt.Errorf("privileges.tmpfs: %q does not begin with a path of the container", t)
		}
	}
	for _, o := range c.SecurityOpt {
		name, value := o, ""
		if i := strings.IndexAny(o, "=:"); i >= 0 {
			name, value = o[:i], o[i+1:]
		}
		switch {
		case name == noNewPrivileges:
			return fmt.Errorf("privileges.security_opt: %s %w; write new_privileges: false at the top level of the file", noNewPrivileges, ErrMoved)
		case name == "" || value == "":
			return fmt.Errorf("privileges.security_opt: %q is not NAME=VALUE", o)
		}
	}
	return nil
}

// TmpfsPaths are the container paths of c's Tmpfs, without their options.
func (c *Container) TmpfsPaths() []string {
	if c == nil {
		return nil
	}
	var paths []string
	for _, t := range c.Tmpfs {
		target, _, _ := strings.Cut(t, ":")
		paths = append(paths, path.Clean(target))
	}
	return paths
}

// Labels are those of c's SecurityOpt that say how SELinux treats the container.
func (c *Container) Labels() []string {
	if c == nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(c.SecurityOpt), func(o string) bool {
		return !strings.HasPrefix(o, "label=") && !strings.HasPrefix(o, "label:")
	})
}

// propagations is how a mount made on one side of a bind mount shows on the other.
var propagations = []string{"private", "rprivate", "shared", "rshared", "slave", "rslave"}

// CheckPropagation returns what is wrong with a volume's written propagation, or nil.
func CheckPropagation(value string) error {
	if value != "" && !slices.Contains(propagations, value) {
		return fmt.Errorf("propagation %q is not one of %s", value, strings.Join(propagations, ", "))
	}
	return nil
}
