package engine

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/render"
)

// manifestFor renders instance's manifest from the same values its
// configuration and deployment files were rendered from, given the files
// already rendered for it. It returns nil for a file written for a person,
// which is not deployed.
func (m Renderer) manifestFor(instance string, files []artefact) ([]byte, error) {
	t, err := m.findTarget(instance)
	if err != nil {
		return nil, err
	}
	if m.InstanceByID(instance) == nil {
		return m.profileManifest(instance, t, files)
	}
	inst := m.InstanceByID(instance)
	if inst == nil {
		return nil, nil
	}
	var node inventory.Node
	for _, n := range m.Data.Inv.Nodes {
		if n.Broken == "" && n.ID == t.Node {
			node = n
		}
	}

	man := bundle.Manifest{
		Schema:   bundle.Schema,
		Node:     t.Node,
		Instance: inventory.LocalName(instance),
		Service:  t.Service,
		Runtime:  inst.RuntimeOr(),
		Platform: node.Platform,
		Download: node.Download,
		Files:    make([]bundle.File, 0, len(files)),
	}
	for _, f := range files {
		man.Files = append(man.Files, bundle.File{Path: f.Output, Executable: f.Executable})
	}

	numbers := inst.Ports.Numbers()
	mappings := m.Data.Derived.Mappings(m.Data.Inv, instance)
	published := m.publishedFor(instance)
	names := make([]string, 0, len(numbers))
	for name := range numbers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		p := bundle.Port{Name: name, Port: numbers[name], Bind: []string{}, Published: published[name]}
		if hm, ok := mappings[name]; ok {
			p.Bind = append(p.Bind, hm.Addresses...)
			if hm.Number != p.Port {
				p.HostPort = hm.Number
			}
		}
		man.Ports = append(man.Ports, p)
	}

	for _, c := range node.JoinedContainers(*inst) {
		man.Networks = append(man.Networks, bundle.Network{
			Name: c.Name, Subnet: c.Subnet, Gateway: c.Gateway, Address: inst.Containers[c.Name],
		})
	}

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
		path := filepath.Join(m.RootPath, dir, confgen.DefaultsFilename)
		defaults, err := os.ReadFile(path)
		if err != nil && !os.IsNotExist(err) {
			return nil, fmt.Errorf("reading defaults %s: %w", path, err)
		}
		overlay := inst.Deploy
		if overlay == nil {
			overlay = map[string]any{}
		}
		values, err := render.DeployValues(defaults, overlay)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", instance, err)
		}
		if root, ok := values["root"].(string); ok {
			man.Root = root
			delete(values, "root")
		}
		if len(values) > 0 {
			man.Deploy = values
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

	return encodeManifest(instance, man)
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
	var ci *derive.ExportInstance
	for i := range m.Data.Derived.ExportInstances {
		if c := &m.Data.Derived.ExportInstances[i]; c.ID == instance && c.Profile != "" && c.Export == "" {
			ci = c
		}
	}
	if ci == nil {
		return nil, nil
	}
	var node inventory.Node
	for _, n := range m.Data.Inv.Nodes {
		if n.Broken == "" && n.ID == ci.Node {
			node = n
		}
	}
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
		Files:    make([]bundle.File, 0, len(files)),
	}
	for _, f := range files {
		man.Files = append(man.Files, bundle.File{Path: f.Output, Executable: f.Executable})
	}
	return encodeManifest(instance, man)
}
