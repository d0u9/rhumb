package engine

import (
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"slices"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/render"
	"github.com/d0u9/rhumb/resolve"
)

// manifestFor renders instance's manifest from the same values its
// configuration and deployment files were rendered from, given the files
// already rendered for it. It returns nil for a file written for a person,
// which is not deployed.
func (m Renderer) manifestFor(instance string, t targetRef, files []artefact) ([]byte, error) {
	inst := m.programByID(instance)
	if inst == nil {
		return m.profileManifest(instance, t, files)
	}
	node, _ := m.Data.Resolved.Node(t.Node, resolve.SkipBroken)

	man := bundle.Manifest{
		Schema:   bundle.Schema,
		Node:     t.Node,
		Instance: inventory.LocalName(instance),
		Service:  t.Service,
		Runtime:  inst.RuntimeOr(),
		Platform: node.Platform,
		Download: node.Download,
		Files:    manifestFiles(files),
		Ports:    m.manifestPorts(instance, inst.Ports),
	}

	for _, c := range node.JoinedContainers(*inst) {
		man.Networks = append(man.Networks, bundle.Network{
			Name: c.Name, Subnet: c.Subnet, Gateway: c.Gateway, Address: inst.Containers[c.Name],
		})
	}

	man.Memberships = m.memberships(*inst, node)

	if inst.Containerised() && len(node.Accounts) > 0 {
		man.Accounts = map[string]bundle.Account{}
		for name, a := range node.Accounts {
			gid, group := a.GID, a.Group
			if gid == 0 {
				gid = a.UID
			}
			if group == "" {
				group = name
			}
			man.Accounts[name] = bundle.Account{UID: a.UID, GID: gid, Group: group}
		}
	}

	if dir, ok := m.Data.DeployDirs[t.Service]; ok && inst.Containerised() {
		if err := m.applyDeployDefaults(instance, dir, inst.Deploy, &man); err != nil {
			return nil, err
		}
	}

	if man.Runtime == inventory.RuntimeHost {
		// Unwritten, the deployment picks its platform's default.
		if dir, _ := inst.Deploy["dir"].(string); dir != "" {
			if !path.IsAbs(dir) {
				return nil, fmt.Errorf("%s: deploy dir %q is not absolute", instance, dir)
			}
			man.Dir = dir
		}
	}

	if docker, ok := m.Data.Dockers[t.Service]; ok && inst.Containerised() {
		if err := m.containerFor(instance, *inst, node, docker, &man); err != nil {
			return nil, err
		}
	}

	if len(inst.Networks) > 0 && (man.Container == nil || man.Container.Compose != "") {
		return nil, fmt.Errorf("%s: writes networks, and service %s writes its own compose file: only a compose file generated from docker.yaml joins one", instance, t.Service)
	}

	return encodeManifest(instance, man)
}

// memberships is the networks inst's container is itself a member of.
func (m Renderer) memberships(inst inventory.Program, node inventory.Node) []bundle.Membership {
	var out []bundle.Membership
	for _, name := range slices.Sorted(maps.Keys(inst.Networks)) {
		network, join := m.Data.Inv.Network(name), inst.Networks[name]
		// Masked, since ctl compares it with what Docker holds.
		prefix, _ := network.Prefix()
		out = append(out, bundle.Membership{Network: name, Subnet: prefix.Masked().String(), Gateway: network.Gateway,
			Parent: node.Uplinks[name], IP: join.IP, MAC: join.MAC})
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

func (m Renderer) applyDeployDefaults(instance, dir string, overlay map[string]any, man *bundle.Manifest) error {
	defaults, err := readDefaults(filepath.Join(m.RootPath, dir), false)
	if err != nil {
		return err
	}
	if overlay == nil {
		overlay = map[string]any{}
	}
	values, err := render.DeployValues(defaults, overlay)
	if err != nil {
		return fmt.Errorf("%s: %w", instance, err)
	}
	if root, ok := values["root"].(string); ok {
		man.Root = root
		delete(values, "root")
	}
	if len(values) > 0 {
		man.Deploy = values
	}
	return nil
}

func encodeManifest(instance string, man bundle.Manifest) ([]byte, error) {
	data, err := bundle.Encode(man)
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
func (m Renderer) profileManifest(instance string, t targetRef, files []artefact) ([]byte, error) {
	ci, ok := m.Data.Derived.ExportInstance(instance)
	if !ok || ci.Profile == "" || ci.Export != "" {
		return nil, nil
	}
	node, _ := m.Data.Resolved.Node(ci.Node, resolve.SkipBroken)
	man := bundle.Manifest{
		Schema:   bundle.Schema,
		Node:     t.Node,
		Instance: inventory.LocalName(instance),
		Service:  ci.Service,
		Runtime:  inventory.RuntimeHost,
		Platform: node.Platform,
		Download: node.Download,
		Profile:  ci.Profile,
		Routes:   m.routesOf(instance),
		Files:    manifestFiles(files),
	}
	return encodeManifest(instance, man)
}
