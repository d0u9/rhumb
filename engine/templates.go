package engine

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/diag"
	"github.com/d0u9/rhumb/render"
)

// serviceTemplates is what Load read of one service's templates: the text
// of each — its own, its deployment's and its exports' — by templatePath,
// the defines its own templates share, and what is wrong with any of them.
// Rendering reads templates from here and never from the root again.
type serviceTemplates struct {
	texts    map[string]string
	partials render.Partials
	problems []diag.Problem
}

// templatePath is a template's path relative to the root, from the
// directory declaring it and the slash-separated name a manifest gives it:
// the key Load reads a template under and every render finds it by.
func templatePath(dir, file string) string {
	return filepath.Join(dir, filepath.FromSlash(file))
}

// loadTemplates reads and checks every template of every valid service,
// once: its own with the partials they share, its deployment's and its
// exports', each given no partials. What is wrong goes into l.Problems as
// well, so check reports what a render would fail on without rendering.
func (l *Loaded) loadTemplates(root string, services []confgen.Service, exports []confgen.ExportDef) {
	l.templates = map[string]serviceTemplates{}
	for _, svc := range services {
		if svc.Invalid {
			continue
		}
		st := serviceTemplates{texts: map[string]string{}}
		own := st.read(root, svc.Dir, fileTemplates(svc.Manifest.Renders()))
		partials := st.read(root, svc.Dir, svc.Partials)
		if len(st.problems) == 0 {
			var problems []diag.Problem
			st.partials, problems = render.ParseService(partials, own)
			st.problems = append(st.problems, problems...)
		}
		// A deployment's and an export's templates share no partials, so
		// each is checked alone, as soon as it is read.
		if svc.Deploy != nil {
			st.checkAlone(root, svc.DeployDir, fileTemplates(svc.Deploy.Files))
		}
		for _, def := range exports {
			if def.Service == svc.Name && !def.Invalid && def.Export.Template != "" {
				st.checkAlone(root, def.Dir, []string{def.Export.Template})
			}
		}
		l.templates[svc.Name] = st
		l.Problems = append(l.Problems, st.problems...)
	}
}

// fileTemplates is the templates among files, leaving out what a tree
// copies.
func fileTemplates(files []confgen.File) []string {
	var out []string
	for _, f := range files {
		if f.Template != "" {
			out = append(out, f.Template)
		}
	}
	return out
}

// read reads files of the directory dir into st, and returns them as
// sources named by templatePath, which is how a problem names them. A file
// that will not read is a problem of its own.
func (st *serviceTemplates) read(root, dir string, files []string) []render.Source {
	var sources []render.Source
	for _, file := range files {
		name := templatePath(dir, file)
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			st.problems = append(st.problems, diag.FileProblem(name, diag.ReadFailure(err)))
			continue
		}
		st.texts[name] = string(data)
		sources = append(sources, render.Source{Name: name, Text: string(data)})
	}
	return sources
}

// checkAlone reads files of dir and checks them with no partials.
func (st *serviceTemplates) checkAlone(root, dir string, files []string) {
	_, problems := render.ParseService(nil, st.read(root, dir, files))
	st.problems = append(st.problems, problems...)
}

// template is the text of service's template at path, as Load read it. A
// service any of whose templates has a problem renders nothing: partials
// that did not parse whole would fail the render somewhere else, for
// another reason than the one check reports.
func (l Loaded) template(service, path string) (string, error) {
	st, ok := l.templates[service]
	switch {
	case !ok:
		return "", fmt.Errorf("service %q: its templates were not loaded", service)
	case len(st.problems) != 0:
		return "", fmt.Errorf("service %q: %s", service, st.problems[0].Message)
	}
	text, ok := st.texts[path]
	if !ok {
		return "", fmt.Errorf("service %q: no template %s was loaded", service, path)
	}
	return text, nil
}
