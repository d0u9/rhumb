package engine

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/diag"
	"github.com/d0u9/rhumb/internal/hostprogram"
	"github.com/d0u9/rhumb/render"
)

// hostFor resolves a host program from its service's deploy.yaml into man.
// view is asked for only when the section holds an expression.
func (m Renderer) hostFor(instance string, d confgen.Deployment, view func() (render.Input, error), man *bundle.Manifest) error {
	fail := func(err error) error {
		return fmt.Errorf("%s: %s: %w", instance, confgen.DeployFilename, err)
	}
	program, err := d.Host.For(man.Platform)
	if err != nil {
		return fail(fmt.Errorf("host: node %s: %w", man.Node, err))
	}
	if program, err = renderProgram(program, view); err != nil {
		return fail(fmt.Errorf("host: %w", err))
	}
	ships, err := m.ships(man.Service)
	if err != nil {
		return err
	}
	d.EnvFiles, err = renderedEnvFiles(m.Data.Manifests[man.Service], d.EnvFiles, man.Files)
	if err != nil {
		return fail(err)
	}
	service := d.HostService(program, ships)
	if len(d.Host.Platforms) > 0 {
		service.Platform = man.Platform
	}
	if err := service.Check(); err != nil {
		return fail(fmt.Errorf("host: %w", err))
	}
	for _, f := range man.Files {
		if first, _, _ := strings.Cut(f.Path, "/"); strings.EqualFold(first, hostprogram.ShipsDir) {
			return fail(fmt.Errorf("%s: %s/ holds what a host program ships; name the output otherwise", f.Path, hostprogram.ShipsDir))
		}
	}
	man.Host = &service
	return nil
}

// renderProgram renders each string of a host section that holds an
// expression.
func renderProgram(p hostprogram.Program, view func() (render.Input, error)) (hostprogram.Program, error) {
	var in *deployView
	return mapExpressions(p, func(text string) (string, error) {
		if in == nil {
			input, err := view()
			if err != nil {
				return "", err
			}
			in = &deployView{in: input}
		}
		return in.str(text)
	})
}

// mapExpressions is p with each string that holds an expression replaced by
// what replace gives for it. A key of a mapping is literal.
func mapExpressions(p hostprogram.Program, replace func(string) (string, error)) (hostprogram.Program, error) {
	var doc yaml.Node
	if err := doc.Encode(p); err != nil {
		return p, err
	}
	var walk func(n *yaml.Node) error
	walk = func(n *yaml.Node) error {
		if n.Kind == yaml.ScalarNode && strings.Contains(n.Value, "{{") {
			value, err := replace(n.Value)
			if err != nil {
				return err
			}
			n.SetString(value)
		}
		for i, child := range n.Content {
			if n.Kind == yaml.MappingNode && i%2 == 0 {
				continue
			}
			if err := walk(child); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(&doc); err != nil {
		return p, err
	}
	var out hostprogram.Program
	return out, doc.Decode(&out)
}

// checkHostSections reports a host section with an expression that will not
// parse, and what it cannot ship, which nothing else would before an instance is
// exported.
func (l *Loaded) checkHostSections(rootPath string) {
	m := Renderer{Data: *l, RootPath: rootPath}
	for _, service := range slices.Sorted(maps.Keys(l.Deployments)) {
		host := l.Deployments[service].Host
		dir, valid := l.ServiceDirs[service]
		if host == nil || !valid {
			continue
		}
		ships, shipsErr := m.ships(service)
		if shipsErr != nil {
			l.Problems = append(l.Problems, diag.FileProblem(filepath.Join(dir, hostprogram.ShipsDir), shipsErr.Error()))
		}
		for _, v := range host.Programs() {
			p := v.Program
			if _, err := mapExpressions(p, func(text string) (string, error) { return text, render.CheckExpression(text) }); err != nil {
				l.Problems = append(l.Problems, diag.FileProblem(filepath.Join(dir, confgen.DeployFilename), fmt.Sprintf("host: %v", err)))
				break // the others hold what is wrong with it too.
			}
			if shipsErr != nil {
				continue
			}
			if err := l.Deployments[service].HostService(p, ships).CheckWritten(); err != nil {
				l.Problems = append(l.Problems, diag.FileProblem(filepath.Join(dir, hostprogram.ShipsDir), err.Error()))
				break
			}
		}
	}
}

// ships lists the files a service holds for its host program, by name.
// Subdirectories are left out, and a link is refused, the directory's own
// included: it would ship files from outside the service.
func (m Renderer) ships(service string) ([]string, error) {
	dir := filepath.Join(m.Data.ServiceDirs[service], hostprogram.ShipsDir)
	info, err := os.Lstat(filepath.Join(m.RootPath, dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s: holds what a host program ships, and is a link or a file, not a directory", dir)
	}
	entries, err := os.ReadDir(filepath.Join(m.RootPath, dir))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if !e.Type().IsRegular() {
			return nil, fmt.Errorf("%s: only regular files are shipped, not links", filepath.Join(dir, e.Name()))
		}
		out = append(out, e.Name())
	}
	return out, nil
}

// shippedFiles reads what man's host program ships, to go beside the
// manifest.
func (m Renderer) shippedFiles(man *bundle.Manifest) ([]artefact, error) {
	if man.Host == nil {
		return nil, nil
	}
	var out []artefact
	for _, name := range man.Host.Ships {
		data, err := os.ReadFile(filepath.Join(m.RootPath, m.Data.ServiceDirs[man.Service], hostprogram.ShipsDir, name))
		if err != nil {
			return nil, err
		}
		out = append(out, artefact{Output: hostprogram.ShipsDir + "/" + name, Bytes: data, Executable: true, Copied: true})
	}
	return out, nil
}

// renderedEnvFiles is the entries of env_files that files holds. One of an each
// pattern may have nothing to render here and is left out; any other is an
// error.
func renderedEnvFiles(service confgen.Manifest, names []string, files []bundle.File) ([]string, error) {
	var out []string
	for _, name := range names {
		if hasFile(files, name) {
			out = append(out, name)
		} else if !service.HasEachOutput(name) {
			return nil, fmt.Errorf("env_files: the service renders no file %s", name)
		}
	}
	return out, nil
}
