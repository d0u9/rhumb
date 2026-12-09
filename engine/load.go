package engine

import (
	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/diag"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/render"
	"github.com/d0u9/rhumb/resolve"
)

// Loaded is the bootstrap every rhumb command starts from: the inventory,
// the service manifests, and their derivation. Inspect's views, the reports
// and export all read the same one.
type Loaded struct {
	Inv         *inventory.Root
	Manifests   map[string]confgen.Manifest
	Exports     map[string]confgen.Export
	ExportDirs  map[string]string
	ServiceDirs map[string]string
	// Deploys and deployDirs hold the deployment half of the services that
	// declare one, keyed by service name. Most services declare none.
	Deploys    map[string]confgen.Deploy
	DeployDirs map[string]string
	// Dockers holds the docker.yaml of the services that declare one: how
	// the deployment tool starts their containers.
	Dockers        map[string]confgen.Docker
	Problems       []diag.Problem
	Derived        *derive.Model
	Resolved       *resolve.Graph
	provided       map[string]map[string]string
	valueUpstreams map[string]render.Reach
	// templates is each valid service's templates, read once here for
	// every render of the service.
	templates map[string]serviceTemplates
}

// Unreadable is Load refusing a root whose table files will not parse. It
// names the first; Problems holds them all, for a report that lists them.
type Unreadable struct{ Problems []diag.Problem }

func (e Unreadable) Error() string {
	if len(e.Problems) == 0 {
		return "inventory will not parse"
	}
	return e.Problems[0].Error()
}

// Load reads rootPath's inventory and services/, and derives from both.
func Load(rootPath string) (Loaded, error) {
	var l Loaded

	inv, err := inventory.Load(rootPath)
	if err != nil {
		return l, err
	}
	if problems := inv.Unreadable(); len(problems) != 0 {
		return l, Unreadable{Problems: problems}
	}
	l.Inv = inv

	confRoot, err := confgen.Load(rootPath)
	if err != nil {
		return l, err
	}
	l.Problems = append(l.Problems, inv.Problems...)
	l.Problems = append(l.Problems, confRoot.Problems...)
	l.addServices(confRoot.Services)
	l.loadTemplates(rootPath, confRoot.Services, confRoot.Exports)

	// An export is keyed by the service it writes out as well as its own
	// name: two services may both offer a "link", and they are two exports
	// rendering two different upstreams. See confgen.ExportKey.
	exports := map[string]confgen.Export{}
	exportDirs := map[string]string{}
	for _, def := range confRoot.Exports {
		if !def.Invalid {
			exports[confgen.ExportKey(def.Service, def.Name)] = def.Export
			exportDirs[confgen.ExportKey(def.Service, def.Name)] = def.Dir
		}
	}
	l.Exports = exports
	l.ExportDirs = exportDirs

	l.Resolved = resolve.Resolve(inv)
	model, err := derive.Derive(l.Resolved, l.Manifests)
	if err != nil {
		return l, err
	}
	l.Derived = model
	l.ResolveProvidedValues()
	// Expanding each needs the derivation; what an instance cannot write is
	// a problem of the root as much as a template that will not parse.
	l.Problems = append(l.Problems, Renderer{Data: l, RootPath: rootPath}.outputProblems()...)

	return l, nil
}

// addServices fills l's per-service maps from the services confgen read.
// A service whose manifest will not load contributes only its deployment
// halves; its problem is already among confgen's.
func (l *Loaded) addServices(services []confgen.Service) {
	l.Manifests = map[string]confgen.Manifest{}
	l.ServiceDirs = map[string]string{}
	l.Deploys = map[string]confgen.Deploy{}
	l.DeployDirs = map[string]string{}
	l.Dockers = map[string]confgen.Docker{}
	for _, svc := range services {
		if svc.Docker != nil {
			l.Dockers[svc.Name] = *svc.Docker
		}
		if !svc.Invalid {
			l.Manifests[svc.Name] = svc.Manifest
			l.ServiceDirs[svc.Name] = svc.Dir
		}
		if svc.Deploy != nil {
			l.Deploys[svc.Name] = *svc.Deploy
			l.DeployDirs[svc.Name] = svc.DeployDir
		}
	}
}
