// Package platform is the vocabulary a node describes its machine in: the
// platforms, the service managers and the runtimes that may be written. What
// each of them does is an adapter's in package deploy.
package platform

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// The runtimes that deliver a program, an instance's `runtime`. Host is a
// process of the machine itself and the default, which is not written; every
// other one runs it in a container. See
// docs/inventory.md#what-runs-the-process.
const (
	Host   = "host"
	Docker = "docker"
	Podman = "podman"
)

// NodeNetwork is the one written value of `network_of`: the container uses its
// node's network and has none of its own. See
// docs/inventory.md#a-container-on-its-nodes-network.
const NodeNetwork = "node"

// Runtimes is every runtime that may be written.
func Runtimes() []string { return []string{Host, Docker, Podman} }

// The service managers a host bundle can register with.
const (
	Launchd = "launchd"
	Systemd = "systemd"
)

// serviceManagers is, per GOOS, the managers that may run its services. The
// first is taken when a node writes none.
var serviceManagers = map[string][]string{
	"darwin": {Launchd},
	"linux":  {Systemd},
}

// inPlace is the managers that may run a bundle from where it is unpacked: the user who
// installs one is the one its program runs as. Any other runs it as root, so nobody else
// may write the directory, which nothing says of where a bundle is unpacked.
var inPlace = []string{Launchd}

// InPlace reports whether a program that manager runs needs no directory to be
// installed in.
func InPlace(manager string) bool { return slices.Contains(inPlace, manager) }

// systems and architectures are the GOOS and GOARCH values of the Go
// toolchain, as `go tool dist list` prints them. They are the words the user
// writes, so they are here and not in a file a user could change.
var (
	systems = []string{"aix", "android", "darwin", "dragonfly", "freebsd", "illumos", "ios", "js", "linux", "netbsd",
		"openbsd", "plan9", "solaris", "wasip1", "windows"}
	architectures = []string{"386", "amd64", "arm", "arm64", "loong64", "mips", "mips64", "mips64le", "mipsle", "ppc64",
		"ppc64le", "riscv64", "s390x", "wasm"}
)

// SharesKernel reports whether containers on platform run under the machine's own
// kernel, and so on its own network, and not in a virtual machine. One that is not
// written is taken to: what installs the program asks the machine.
func SharesKernel(platform string) bool { return platform == "" || OS(platform) == "linux" }

// OS is the GOOS of a GOOS/GOARCH.
func OS(platform string) string {
	goos, _, _ := strings.Cut(platform, "/")
	return goos
}

// Check returns why platform is not a GOOS/GOARCH, or nil.
func Check(platform string) error {
	goos, arch, ok := strings.Cut(platform, "/")
	switch {
	case !ok:
		return fmt.Errorf("platform %q is not os/arch, such as linux/amd64", platform)
	case !slices.Contains(systems, goos):
		return fmt.Errorf("platform %q: %q is no system; it is one of %s", platform, goos, strings.Join(systems, ", "))
	case !slices.Contains(architectures, arch):
		return fmt.Errorf("platform %q: %q is no architecture; it is one of %s", platform, arch, strings.Join(architectures, ", "))
	}
	return nil
}

// ServiceManagers is every service manager that may be written, in order.
func ServiceManagers() []string {
	var out []string
	for _, names := range serviceManagers {
		out = append(out, names...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// CheckServiceManager returns why a node of platform cannot write name as its
// service manager, or nil. An empty platform allows every manager.
func CheckServiceManager(platform, name string) error {
	if all := ServiceManagers(); !slices.Contains(all, name) {
		return fmt.Errorf("service_manager %q is not one of %s", name, strings.Join(all, ", "))
	}
	if platform != "" && !slices.Contains(serviceManagers[OS(platform)], name) {
		return fmt.Errorf("service_manager %s does not run on platform %s", name, platform)
	}
	return nil
}

// ServiceManager is the manager of a machine of platform: the one its node
// writes, else its system's default.
func ServiceManager(platform, written string) (string, error) {
	if written != "" {
		return written, CheckServiceManager(platform, written)
	}
	names := serviceManagers[OS(platform)]
	if len(names) == 0 {
		return "", fmt.Errorf("platform %s has no service manager rhumb registers with; it has them for %s",
			platform, strings.Join(slices.Sorted(maps.Keys(serviceManagers)), ", "))
	}
	return names[0], nil
}
