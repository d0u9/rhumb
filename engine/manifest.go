package engine

import (
	"cmp"
	"fmt"
	"maps"
	"slices"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/internal/envfile"
	"github.com/d0u9/rhumb/internal/platform"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/render"
	"github.com/d0u9/rhumb/resolve"
)

// manifestFor assembles instance's manifest from the same values its
// configuration files were rendered from, given the files
// already rendered for it. It returns nil for a file written for a person,
// which is not deployed.
func (m Renderer) manifestFor(instance string, t targetRef, files []artefact) (*bundle.Manifest, error) {
	inst := m.programByID(instance)
	if inst == nil {
		return m.profileManifest(instance, t, files)
	}
	node, _ := m.Data.Resolved.Node(t.Node, resolve.SkipBroken)

	man := bundle.Manifest{
		Schema:         bundle.Schema,
		Node:           t.Node,
		Instance:       inventory.LocalName(instance),
		Service:        t.Service,
		Runtime:        inst.RuntimeOr(),
		Platform:       node.Platform,
		ServiceManager: node.ServiceManager,
		Download:       node.Download,
		Commands:       node.Dirs.Commands,
		Files:          manifestFiles(files),
		Ports:          m.manifestPorts(instance, inst.Ports),
		Limits:         m.Data.Manifests[t.Service].LimitsFor(inst.Limits),
	}

	for _, c := range node.JoinedContainers(*inst) {
		man.Networks = append(man.Networks, bundle.Network{
			Name: c.Name, Subnet: c.Subnet, Gateway: c.Gateway, Address: inst.Containers[c.Name],
		})
	}

	man.Memberships = m.memberships(*inst, node)

	if inst.Containerised() {
		man.NetworkOf, man.NodeGateway = inst.NetworkOf, m.Data.Derived.NodeGateway(inst.ID)
		for _, c := range m.Data.Derived.GatewayNetworks(inst.ID) {
			man.Gateways = append(man.Gateways, bundle.Network{Name: c.Name, Subnet: c.Subnet, Gateway: c.Gateway})
		}
		man.Accounts = containerAccounts(node)
	}

	if man.Runtime == platform.Host {
		if err := cmp.Or(setHostDir(&man, node, inst.Deploy), setHostAccount(&man, node, inst.Deploy)); err != nil {
			return nil, fmt.Errorf("%s: deploy: %w", instance, err)
		}
	}

	deployment := m.Data.Deployments[t.Service]
	var err error
	if man.Mode, man.Schedule, err = deployment.RunOf(inst.Deploy); err != nil {
		return nil, fmt.Errorf("%s: deploy: %w", instance, err)
	}
	man.Privileges = deployment.Privileges
	if deployment.Container != nil && inst.Containerised() {
		if err := m.containerFor(instance, *inst, node, *deployment.Container, &man); err != nil {
			return nil, err
		}
	}
	if deployment.Host != nil && !inst.Containerised() {
		view := func() (render.Input, error) {
			return m.deploymentInput(m.deploymentSpec(*inst, node), composeTemplate, nil)
		}
		if err := m.hostFor(instance, deployment, view, &man); err != nil {
			return nil, err
		}
	}

	if err := checkManifest(instance, man); err != nil {
		return nil, err
	}
	if man.Host != nil || man.Container != nil && man.Container.Compose == "" {
		if err := checkEnvFiles(instance, deployment.EnvFiles, files); err != nil {
			return nil, err
		}
	}

	if len(inst.Networks) > 0 && (man.Container == nil || man.Container.Compose != "") {
		return nil, fmt.Errorf("%s: writes networks, and service %s writes its own compose file: only a compose file generated from deploy.yaml joins one", instance, t.Service)
	}

	return &man, nil
}

// containerAccounts is the accounts of node a container may run as, or nil.
func containerAccounts(node inventory.Node) map[string]bundle.Account {
	if len(node.Accounts) == 0 {
		return nil
	}
	out := map[string]bundle.Account{}
	for name, a := range node.Accounts {
		out[name] = numericAccount(name, a)
	}
	return out
}

func numericAccount(name string, a inventory.Account) bundle.Account {
	gid, group := a.PrimaryGroup(name)
	return bundle.Account{UID: a.UID, GID: gid, Group: group}
}

// setHostDir puts in man the directory a process of node is installed in. Without one,
// a build says whether its service manager can do without.
func setHostDir(man *bundle.Manifest, node inventory.Node, deploy map[string]any) (err error) {
	man.Dir, man.DirRoot, err = node.HostDir(man.Service, deploy)
	return err
}

// setHostAccount puts the account that deploy has a process of node run as in man.
func setHostAccount(man *bundle.Manifest, node inventory.Node, deploy map[string]any) error {
	name, a, err := node.HostAccount(deploy)
	if err != nil || name == "" {
		return err
	}
	man.Account, man.Accounts = name, map[string]bundle.Account{name: numericAccount(name, a)}
	return nil
}

// memberships is the networks inst's container is itself a member of.
func (m Renderer) memberships(inst inventory.Program, node inventory.Node) []bundle.Membership {
	var out []bundle.Membership
	for _, name := range slices.Sorted(maps.Keys(inst.Networks)) {
		network, join := m.Data.Inv.Network(name), inst.Networks[name]
		// Masked, since ctl compares it with what Docker holds.
		prefix, _ := network.Prefix()
		out = append(out, bundle.Membership{Network: name, Subnet: prefix.Masked().String(), Gateway: network.Gateway,
			Parent: node.Uplinks[name], IP: join.IP, MAC: join.MAC, IPv6: join.IPv6})
	}
	return out
}

func manifestFiles(files []artefact) []bundle.File {
	out := make([]bundle.File, 0, len(files))
	for _, f := range files {
		out = append(out, bundle.File{Path: f.Output, Executable: f.Executable})
	}
	return out
}

func (m Renderer) manifestPorts(instance string, ports inventory.Ports) []bundle.Port {
	numbers := ports.Numbers()
	mappings := m.Data.Derived.Mappings(instance)
	published := m.publishedFor(instance)

	var out []bundle.Port
	for _, name := range slices.Sorted(maps.Keys(numbers)) {
		p := bundle.Port{Name: name, Port: numbers[name], Bind: []string{}, Published: published[name]}
		if hm, ok := mappings[name]; ok {
			p.Bind = append(p.Bind, hm.Addresses...)
			if hm.Number != p.Port {
				p.HostPort = hm.Number
			}
		}
		out = append(out, p)
	}
	return out
}

func encodeManifest(instance string, man *bundle.Manifest) ([]byte, error) {
	data, err := bundle.Encode(*man)
	if err != nil {
		return nil, fmt.Errorf("%s: manifest: %w", instance, err)
	}
	return data, nil
}

// profileManifest is the manifest of a device profile that runs a program,
// and nil for every other derived file, which is for a person. The profile
// is one process: its configuration is its whole setup on the device, so
// the manifest carries no ports, networks or accounts, and names the routes
// the configuration was rendered with.
func (m Renderer) profileManifest(instance string, t targetRef, files []artefact) (*bundle.Manifest, error) {
	ci, ok := m.Data.Derived.ExportInstance(instance)
	if !ok || ci.Profile == "" || ci.Export != "" {
		return nil, nil
	}
	node, _ := m.Data.Resolved.Node(ci.Node, resolve.SkipBroken)
	man := bundle.Manifest{
		Schema:         bundle.Schema,
		Node:           t.Node,
		Instance:       inventory.LocalName(instance),
		Service:        ci.Service,
		Runtime:        platform.Host,
		Platform:       node.Platform,
		ServiceManager: node.ServiceManager,
		Download:       node.Download,
		Commands:       node.Dirs.Commands,
		Profile:        ci.Profile,
		Routes:         m.routesOf(instance),
		Files:          manifestFiles(files),
		Limits:         m.Data.Manifests[ci.Service].LimitsFor(node.Profiles[ci.Profile].Limits),
	}
	if deployment := m.Data.Deployments[ci.Service]; deployment.Host != nil {
		var err error
		if man.Mode, man.Schedule, err = deployment.RunOf(node.Profiles[ci.Profile].Deploy); err != nil {
			return nil, fmt.Errorf("%s: deploy: %w", instance, err)
		}
		man.Privileges = deployment.Privileges
		deploy := node.Profiles[ci.Profile].Deploy
		if err := cmp.Or(setHostDir(&man, node, deploy), setHostAccount(&man, node, deploy)); err != nil {
			return nil, fmt.Errorf("%s: deploy: %w", instance, err)
		}
		view := func() (render.Input, error) {
			plan, err := m.planTarget(instance, t)
			if err != nil {
				return render.Input{}, err
			}
			return m.profileInput(instance, plan.spec)
		}
		if err := m.hostFor(instance, deployment, view, &man); err != nil {
			return nil, err
		}
		if err := checkManifest(instance, man); err != nil {
			return nil, err
		}
		if err := checkEnvFiles(instance, deployment.EnvFiles, files); err != nil {
			return nil, err
		}
	}
	return &man, nil
}

// checkManifest refuses what no platform could run.
func checkManifest(instance string, man bundle.Manifest) error {
	if err := man.Check(); err != nil {
		return fmt.Errorf("%s: %s: %w", instance, confgen.DeployFilename, err)
	}
	return nil
}

// checkEnvFiles refuses a rendered file of env_files that is not in the format
// of one. The error names a line and quotes nothing of it.
func checkEnvFiles(instance string, names []string, files []artefact) error {
	for _, f := range files {
		if !slices.Contains(names, f.Output) {
			continue
		}
		if _, err := envfile.Parse(f.Bytes); err != nil {
			return fmt.Errorf("%s: env_files: %s: %w", instance, f.Output, err)
		}
	}
	return nil
}
