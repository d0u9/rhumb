package engine

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/diag"
	"github.com/d0u9/rhumb/resolve"
	"github.com/d0u9/rhumb/target"
)

// fileRender is one output a target writes: a file entry with each
// resolved to a concrete output, and the entry of the values mapping its
// template reads through item.
type fileRender struct {
	confgen.File
	item map[string]any
}

// renderPlan is every output one render of a target writes, in order:
// each entry expanded from the instance's values. Rendering, the bundle and
// check all read it, so none of them works from the declaration instead.
type renderPlan struct {
	spec    renderSpec
	outputs []fileRender
}

// targetPlan is a target's configuration and, for a containerised
// instance, its deployment: their outputs share the instance's directory,
// so they are checked together.
type targetPlan struct {
	config, deploy renderPlan
}

// planTarget plans everything a target writes: its configuration, and its
// deployment when it is a containerised instance of a service with deploy/.
func (m Renderer) planTarget(instance string, t targetRef) (targetPlan, error) {
	config, err := m.planConfig(instance, t)
	if err != nil {
		return targetPlan{}, err
	}
	plan := targetPlan{config: config}
	if decl, ok := m.Data.Deploys[t.Service]; ok && t.Export == "" {
		if p := m.programByID(instance); p != nil && p.Containerised() {
			node, _ := m.Data.Resolved.Node(t.Node, resolve.SkipBroken)
			spec := m.deploymentSpec(*p, node, decl.Defaults)
			spec.dir, spec.files = m.Data.DeployDirs[t.Service], decl.Files
			plan.deploy, err = planRender(instance, spec, nil)
			if err != nil {
				return targetPlan{}, err
			}
		}
	}
	if err := checkPlanOutputs(instance, plan.config, plan.deploy); err != nil {
		return targetPlan{}, err
	}
	return plan, nil
}

// planConfig plans a target's configuration. Only the instance's own
// values supply the keys of each: a mapping in defaults.yaml does not, so
// which files exist is written in one place.
func (m Renderer) planConfig(instance string, t targetRef) (renderPlan, error) {
	spec, err := m.specFor(instance, t)
	if err != nil {
		return renderPlan{}, err
	}
	if spec.service && len(spec.files) == 0 {
		return renderPlan{}, fmt.Errorf("%s: service %q renders nothing", instance, t.Service)
	}
	data := m.instanceData(instance, spec, programTemplate)
	values, _ := data["values"].(map[string]any)
	return planRender(instance, spec, values)
}

// planRender expands spec's files against values, in declaration order.
func planRender(instance string, spec renderSpec, values map[string]any) (renderPlan, error) {
	files := make([]fileRender, 0, len(spec.files))
	for _, file := range spec.files {
		if file.Each == "" {
			files = append(files, fileRender{File: file})
			continue
		}
		var err error
		files, err = appendEach(files, file, values)
		if err != nil {
			return renderPlan{}, fmt.Errorf("%s: values[%q]: %w", instance, file.Each, err)
		}
	}
	return renderPlan{spec: spec, outputs: files}, nil
}

// checkPlanOutputs refuses outputs of plans that land on one another, by
// the rule a manifest's own outputs follow at load.
func checkPlanOutputs(instance string, plans ...renderPlan) error {
	err := confgen.CheckOutputs(func(yield func(string) bool) {
		for _, plan := range plans {
			for _, file := range plan.outputs {
				if !yield(file.Output) {
					return
				}
			}
		}
	})
	if err != nil {
		return fmt.Errorf("%s: %w", instance, err)
	}
	return nil
}

// appendEach appends one output per key of the mapping file.Each names, in
// key order, so a render is stable. A missing or empty mapping writes
// nothing.
func appendEach(out []fileRender, file confgen.File, values map[string]any) ([]fileRender, error) {
	value := values[file.Each]
	if value == nil {
		return out, nil
	}
	items, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("expected a mapping with string keys, got %T", value)
	}
	for _, key := range slices.Sorted(maps.Keys(items)) {
		output, err := file.OutputForKey(key)
		if err != nil {
			return nil, fmt.Errorf("key %q: %w", key, err)
		}
		concrete := file
		concrete.Output, concrete.Each = output, ""
		out = append(out, fileRender{File: concrete, item: map[string]any{"key": key, "value": items[key]}})
	}
	return out, nil
}

// outputProblems is what the planned outputs of every instance cannot
// write, found without executing a template or reading a secret: the
// render uses the same planner. A problem names the file the instance is
// declared in, since that is where its values are. It also reports a file
// docker.yaml places, or restarts on, through an each pattern alone when no
// instance renders it: the key part of the name is then likely misspelt.
func (m Renderer) outputProblems() []diag.Problem {
	var problems []diag.Problem
	rendered := map[string][]string{}
	for _, t := range target.List(m.Data.Resolved, m.Data.Derived) {
		if t.Broken != "" || t.Export != "" || !m.plansOutputs(t.Service) {
			continue
		}
		plan, err := m.planTarget(t.Instance, targetRef{Node: t.Node, Service: t.Service})
		if err != nil {
			problems = append(problems, diag.OutputProblem(m.declaredIn(t.Instance), err.Error()))
			continue
		}
		for _, file := range plan.config.outputs {
			rendered[t.Service] = append(rendered[t.Service], file.Output)
		}
	}
	for _, service := range slices.Sorted(maps.Keys(m.Data.Dockers)) {
		problems = append(problems, m.unrenderedDockerNames(service, rendered[service])...)
	}
	return problems
}

// plansOutputs reports whether service has outputs only an instance can
// settle: an each entry, or a deployment whose files share the instance's
// directory with its configuration.
func (m Renderer) plansOutputs(service string) bool {
	_, deploys := m.Data.Deploys[service]
	return deploys || slices.ContainsFunc(m.Data.Manifests[service].Renders(), func(f confgen.File) bool { return f.Each != "" })
}

// declaredIn is the file instance is written in, or empty for one no file
// declares.
func (m Renderer) declaredIn(instance string) string {
	if p := m.programByID(instance); p != nil {
		return p.Path
	}
	return ""
}

// unrenderedDockerNames is each file service's docker.yaml places or
// restarts on that only an each pattern of the service accounts for, and
// that no instance renders.
func (m Renderer) unrenderedDockerNames(service string, rendered []string) []diag.Problem {
	manifest, ok := m.Data.Manifests[service]
	if !ok {
		return nil
	}
	docker := m.Data.Dockers[service]
	names := slices.Sorted(maps.Keys(docker.Files))
	for _, entry := range docker.RestartOn {
		if !strings.HasSuffix(entry, "/") {
			names = append(names, entry)
		}
	}
	var problems []diag.Problem
	for _, name := range names {
		if !manifest.HasEachOutput(name) || slices.Contains(rendered, name) {
			continue
		}
		file := filepath.Join(m.Data.ServiceDirs[service], confgen.DockerFilename)
		problems = append(problems, diag.FileProblem(file, fmt.Sprintf("%s matches an each output, but no instance renders it", name)))
	}
	return problems
}
