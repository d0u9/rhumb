package engine

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/internal/logging"
	"github.com/d0u9/rhumb/internal/privilege"
	"github.com/d0u9/rhumb/internal/runmode"
	"github.com/d0u9/rhumb/internal/schedule"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/render"
)

// deployView renders the expressions of one instance's deploy.yaml: each
// string value is a template executed with the instance's deployment view.
type deployView struct {
	in render.Input
}

func (v deployView) str(s string) (string, error) {
	if !strings.Contains(s, "{{") {
		return s, nil
	}
	in := v.in
	in.Template = s
	out, err := render.Render(in)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// hostPlace is where a file with `host` is copied to, or "" when the
// expression chose nowhere and the file is not placed. A place marked
// external but inside the instance's own mnt/ is refused.
func (v deployView) hostPlace(c *bundle.Container, output string, spec confgen.ContainerFile) (string, error) {
	host, err := v.str(spec.Host)
	if err != nil || host == "" {
		return "", err
	}
	place := path.Join(host, output)
	installed := place
	if !path.IsAbs(installed) {
		installed = path.Join(c.Dir, installed)
	}
	if spec.External {
		if err := checkExternal(c, installed); err != nil {
			return "", fmt.Errorf("files.%s: %w", output, err)
		}
	}
	return place, nil
}

// checkExternal refuses a path declared external that lies inside the
// instance's own mnt/.
func checkExternal(c *bundle.Container, name string) error {
	if c.InRuntime(name) {
		return fmt.Errorf("external host path %s is inside host directory %s", name, path.Join(c.Dir, bundle.RuntimeDir))
	}
	return nil
}

// containerFor resolves instance's container from its service's deploy.yaml
// and fills files' places and ports' transports.
func (m Renderer) containerFor(instance string, inst inventory.Program, node inventory.Node, declared confgen.Container, man *bundle.Manifest) error {
	settings, err := m.composeSettings(instance, inst, node, declared)
	if err != nil {
		return err
	}
	fallback := node.InstallDir(true, inst.Service)
	dir, err := declared.WrittenDir(fallback, inst.Deploy)
	if err != nil {
		return settings.fail("%v", err)
	}
	if dir, err = settings.view.str(dir); err != nil {
		return err
	}
	// An expression may choose no directory of its own.
	dir = cmp.Or(dir, fallback)
	if dir == "" {
		return settings.fail("nothing says where it is installed: write dirs.container on node %s, or dir in its deploy", node.ID)
	}
	if !path.IsAbs(dir) {
		return settings.fail("dir %q is not absolute", dir)
	}
	c := bundle.Container{Dir: dir, Assets: declared.Assets, Superuser: declared.Superuser}
	if err := settings.checkRuntimeRoots(declared, man.Files); err != nil {
		return err
	}
	if declared.Compose != "" {
		return m.ownCompose(instance, inst.Deploy, declared, c, man, settings.view)
	}
	if err := settings.applyFields(&c, instance, node, inst.Deploy, declared.Defaults); err != nil {
		return err
	}
	// Ports: every one the instance listens on has a transport.
	for i, p := range man.Ports {
		t, ok := declared.Ports[p.Name]
		if !ok {
			return settings.fail("port %s has no transport in ports", p.Name)
		}
		man.Ports[i].Transport = t
	}

	if err := settings.placeComposeFiles(&c, declared, man); err != nil {
		return err
	}
	if err := settings.composeEnvironment(&c, declared.Environment); err != nil {
		return err
	}
	if err := settings.composeVolumes(&c, declared.Volumes); err != nil {
		return err
	}
	if err := settings.composeLifecycle(&c, declared, man); err != nil {
		return err
	}
	man.Container = &c
	return man.CheckContainerAssets()
}

type composeSettings struct {
	service confgen.Manifest
	values  map[string]any
	view    deployView
	fail    func(string, ...any) error
}

func (m Renderer) composeSettings(instance string, inst inventory.Program, node inventory.Node, declared confgen.Container) (composeSettings, error) {
	fail := func(format string, args ...any) error {
		return fmt.Errorf("%s: %s: %s", instance, confgen.DeployFilename, fmt.Sprintf(format, args...))
	}
	if err := confgen.CheckDeploy("deploy", inst.Deploy); err != nil {
		return composeSettings{}, fmt.Errorf("%s: %w", instance, err)
	}
	defaults, err := yaml.Marshal(declared.Defaults)
	if err != nil {
		return composeSettings{}, err
	}
	spec := m.deploymentSpec(inst, node)
	input, err := m.deploymentInput(spec, composeTemplate, defaults)
	if err != nil {
		return composeSettings{}, err
	}
	values, err := render.DeployValues(defaults, input.Overlay)
	if err != nil {
		return composeSettings{}, fmt.Errorf("%s: %w", instance, err)
	}

	view := deployView{in: input}

	return composeSettings{service: m.Data.Manifests[inst.Service], values: values, view: view, fail: fail}, nil
}

func (s composeSettings) text(key string) (string, error) {
	switch v := s.values[key].(type) {
	case nil:
		return "", nil
	case string:
		return s.view.str(v)
	default:
		return "", s.fail("deploy %s: %v is not a string", key, v)
	}
}

func (s composeSettings) applyFields(c *bundle.Container, instance string, node inventory.Node, deploy, defaults map[string]any) error {
	text := func(apply func(string) error) func(string) error {
		return func(key string) error {
			value, err := s.text(key)
			if err != nil {
				return err
			}
			return apply(value)
		}
	}
	fields := []struct {
		key   string
		apply func(string) error
	}{
		{"container_name", text(func(value string) error {
			c.Name = cmp.Or(value, inventory.LocalName(instance))
			return nil
		})},
		{"hostname", text(func(value string) error {
			c.Hostname = cmp.Or(value, c.Name)
			return nil
		})},
		{"image", text(func(value string) error {
			if value == "" {
				return s.fail("no image: set defaults.image, or the instance's deploy.image")
			}
			c.Image = value
			return nil
		})},
		{"logging", func(key string) error {
			for _, layer := range []map[string]any{deploy, defaults} {
				if value, set := layer[key]; set {
					var err error
					c.Logging, err = logging.Parse(value)
					return err
				}
			}
			c.Logging = node.Logging.Clone()
			return nil
		}},
		{"account", text(func(value string) error { return s.composeAccount(c, node, value) })},
		{"dns", func(key string) error {
			if dns, ok := s.values[key].([]any); ok {
				for _, d := range dns {
					c.DNS = append(c.DNS, fmt.Sprint(d))
				}
			}
			return nil
		}},
	}
	for _, field := range fields {
		if err := field.apply(field.key); err != nil {
			return err
		}
	}
	return nil
}

func (s composeSettings) composeAccount(c *bundle.Container, node inventory.Node, account string) error {
	if account == "" {
		return nil
	}
	a, ok := node.Accounts[account]
	if !ok {
		return s.fail("account %q is not in node %s's accounts", account, node.ID)
	}
	gid, _ := a.PrimaryGroup(account)
	c.User = strconv.Itoa(a.UID) + ":" + strconv.Itoa(gid)
	return nil
}

// checkComposeOutput refuses an output whose path install keeps for
// itself or the program.
func (s composeSettings) checkComposeOutput(output string, declared confgen.Container) error {
	if output == "compose.yaml" {
		return s.fail("compose.yaml is the compose file install writes; name the output otherwise")
	}
	if first, _, _ := strings.Cut(output, "/"); strings.EqualFold(first, bundle.RuntimeDir) {
		return s.fail("%s: %s/ is where install puts what the container sees; name the output without it", output, bundle.RuntimeDir)
	}
	if first, _, _ := strings.Cut(output, "/"); declared.State[first].Target != "" && !declared.State[first].Named {
		return s.fail("%s is inside state.%s, which is the program's own", output, first)
	}
	return nil
}

// checkRuntimeRoots refuses a runtime directory that holds no output, which
// would leave a misnamed one's files outside the runtime tree.
func (s composeSettings) checkRuntimeRoots(declared confgen.Container, files []bundle.File) error {
	for _, root := range declared.Runtime {
		if first, _, _ := strings.Cut(root, "/"); strings.EqualFold(first, bundle.RuntimeDir) {
			return s.fail("runtime: name %q without %s/", root, bundle.RuntimeDir)
		}
		held := slices.ContainsFunc(files, func(f bundle.File) bool { return strings.HasPrefix(f.Path, root+"/") })
		if !held && !s.service.HasEachOutput(root+"/") {
			return s.fail("runtime: the service renders no file below %s/", root)
		}
	}
	return nil
}

func (s composeSettings) placeComposeFiles(c *bundle.Container, declared confgen.Container, man *bundle.Manifest) error {
	// Files: each rendered file's place in the instance's directory, or on
	// the machine, and the mounts that reach them.
	for i, f := range man.Files {
		spec := declared.Files[f.Path]
		mode := spec.Mode
		place := f.Path
		mount := declared.MountOf(f.Path)
		if err := s.checkComposeOutput(f.Path, declared); err != nil {
			return err
		}
		switch {
		case mount != "":
			place = bundle.RuntimePath(f.Path)
			if mode == "" {
				mode = declared.Mounts[mount].Mode
			}
		case slices.Contains(declared.EnvFiles, f.Path):
			place = bundle.RuntimePath(f.Path)
			mode = envFileMode(mode)
		case spec.Host != "":
			var err error
			if place, err = s.view.hostPlace(c, f.Path, spec); err != nil {
				return s.fail("%v", err)
			}
		case spec.Target != "":
			place = bundle.RuntimePath(f.Path)
			c.Mounts = append(c.Mounts, bundle.Mount{Source: path.Join(c.Dir, place), Target: spec.Target, ReadOnly: true})
		case declared.RuntimeOutput(f.Path):
			place = bundle.RuntimePath(f.Path)
		}
		man.Files[i].Place = place
		man.Files[i].Mode = fileMode(mode, f.Executable)
		man.Files[i].External = spec.External && place != ""
	}
	for name := range declared.Files {
		if !hasFile(man.Files, name) && !s.service.HasEachOutput(name) {
			return s.fail("files.%s: the service renders no such file", name)
		}
	}
	envFiles, err := renderedEnvFiles(s.service, declared.EnvFiles, man.Files)
	if err != nil {
		return s.fail("%v", err)
	}
	for _, name := range envFiles {
		c.EnvFiles = append(c.EnvFiles, bundle.RuntimePath(name))
	}
	return s.placeComposeMounts(c, declared, man)
}

func (s composeSettings) placeComposeMounts(c *bundle.Container, declared confgen.Container, man *bundle.Manifest) error {
	for _, name := range slices.Sorted(maps.Keys(declared.Mounts)) {
		mt := declared.Mounts[name]
		asset := declared.HasAssetMount(name)
		allowEmpty := s.service.HasEachOutput(name + "/")
		held := slices.ContainsFunc(man.Files, func(f bundle.File) bool { return declared.MountOf(f.Path) == name })
		if !held && !allowEmpty && !asset {
			return s.fail("mounts.%s: the service renders no file below %s/", name, name)
		}
		for _, f := range man.Files {
			if confgen.Encloses(f.Path, name) {
				return s.fail("mounts.%s: output %q is a file where the mount needs a directory", name, f.Path)
			}
		}
		dirMode := ""
		if mt.Mode != "" && strings.HasSuffix(mt.Mode, "00") {
			dirMode = "0700"
		}
		mount := bundle.Mount{Source: path.Join(c.Dir, bundle.RuntimePath(name)), Target: mt.Target, ReadOnly: !mt.Writable, Create: true, AllowEmpty: allowEmpty || asset, Mode: dirMode, Owner: mt.Owner}
		if asset {
			mount.FileMode = fileMode(mt.Mode, false)
		}
		c.Mounts = append(c.Mounts, mount)
	}
	for _, name := range slices.Sorted(maps.Keys(declared.State)) {
		s := declared.State[name]
		if s.Named {
			if c.Volumes == nil {
				c.Volumes = map[string]string{}
			}
			c.Volumes[name] = s.Target
			continue
		}
		c.Mounts = append(c.Mounts, bundle.Mount{Source: path.Join(c.Dir, bundle.RuntimePath(name)), Target: s.Target, Create: true, State: true})
	}

	return nil
}

func (s composeSettings) composeEnvironment(c *bundle.Container, environment map[string]string) error {
	if len(environment) > 0 {
		c.Environment = map[string]string{}
		for k, v := range environment {
			r, err := s.view.str(v)
			if err != nil {
				return err
			}
			c.Environment[k] = r
		}
	}

	return nil
}

func (s composeSettings) composeVolumes(c *bundle.Container, serviceVolumes []map[string]any) error {
	var volumes []any
	for _, v := range serviceVolumes {
		volumes = append(volumes, v)
	}
	instanceVolumes, _ := s.values["volumes"].([]any)
	volumes = append(volumes, instanceVolumes...)
	for i, v := range volumes {
		mv, err := volumeOf(v, s.view)
		if err != nil {
			return s.fail("volumes[%d]: %v", i, err)
		}
		if mv.Source == "" {
			continue
		}
		if mv.External {
			if err := checkExternal(c, mv.Source); err != nil {
				return s.fail("volumes[%d]: %v", i, err)
			}
		}
		c.Mounts = append(c.Mounts, mv)
	}

	return nil
}

func (s composeSettings) composeLifecycle(c *bundle.Container, declared confgen.Container, man *bundle.Manifest) error {
	c.Privileges = declared.Privileges
	c.Reload = declared.Reload
	for _, e := range declared.RestartOn {
		matched := false
		for _, f := range man.Files {
			if confgen.RestartOnMatches(e, f.Path) {
				matched = true
			}
		}
		if !matched && !s.service.HasEachOutput(e) {
			return s.fail("restart_on %q names no output of the service", e)
		}
	}
	c.RestartOn = declared.RestartOn
	c.Entrypoint = slices.Clone(declared.Entrypoint)
	if declared.Command != nil {
		args := slices.Clone(declared.Command)
		c.Command = &args
	}
	c.Check = declared.Check
	if declared.Setup != "" {
		if !hasFile(man.Files, declared.Setup) {
			return s.fail("setup: the service renders no file %s", declared.Setup)
		}
		c.Setup = declared.Setup
	}

	return nil
}

// ownCompose resolves the container of a service that writes its own compose
// file: only the directory, the files' places and the scripts.
func (m Renderer) ownCompose(instance string, overlay map[string]any, declared confgen.Container, c bundle.Container, man *bundle.Manifest, view deployView) error {
	fail := func(format string, args ...any) error {
		return fmt.Errorf("%s: %s: %s", instance, confgen.DeployFilename, fmt.Sprintf(format, args...))
	}
	takes := []string{"dir", "start", schedule.Key}
	if man.Schedule != nil {
		takes = append(takes, "stop_timeout")
	}
	for key := range overlay {
		if !slices.Contains(takes, key) {
			return fail("deploy.%s: the service writes its own compose file; its deploy takes only %s", key, strings.Join(takes, ", "))
		}
	}
	if start, written := overlay["start"]; written && man.Schedule == nil && start != runmode.StartManual {
		return fail("deploy.start: the service writes its own compose file, which says when its containers start; write %s, which leaves them down, or leave it out", runmode.StartManual)
	}
	// What the shared fields say beyond that is for a host section.
	// With a schedule, they say how the script it runs is started and stopped.
	if man.Schedule == nil {
		manual := man.Manual()
		man.Mode = runmode.Mode{}
		if manual {
			man.Start = runmode.StartManual
		}
	}
	man.Privileges = privilege.Privileges{}
	for _, name := range []string{declared.Compose, declared.Setup, declared.Run, declared.Teardown} {
		if name != "" && !hasFile(man.Files, name) {
			return fail("the service renders no file %s", name)
		}
	}
	for i, f := range man.Files {
		spec := declared.Files[f.Path]
		place := f.Path
		if declared.RuntimeOutput(f.Path) {
			place = bundle.RuntimePath(f.Path)
		}
		if spec.Host != "" {
			var err error
			if place, err = view.hostPlace(&c, f.Path, spec); err != nil {
				return fail("%v", err)
			}
		}
		if f.Path == declared.Compose {
			// Installed as compose.yaml, as every instance's is.
			place = ""
		}
		man.Files[i].Place = place
		mode := spec.Mode
		if slices.Contains(declared.EnvFiles, f.Path) {
			mode = envFileMode(mode)
		}
		man.Files[i].Mode = fileMode(mode, f.Executable)
		man.Files[i].External = spec.External && place != ""
	}
	storage, err := composeStorage(declared.ComposeStorage, &c, view)
	if err != nil {
		return fail("compose_storage.%v", err)
	}
	c.Compose = declared.Compose
	c.ComposeStorage = storage
	c.Setup = declared.Setup
	c.Teardown = declared.Teardown
	c.Run = declared.Run
	man.Container = &c
	return nil
}

// composeStorage resolves what a service declares about its own compose
// file's storage, or nil when it declares nothing. A path rendering empty
// drops its entry, as a volume's source does. A path stands for itself and
// not for what is below it, so no entry can turn the check off.
func composeStorage(declared *confgen.ComposeStorage, c *bundle.Container, view deployView) (*bundle.ComposeStorage, error) {
	if declared == nil {
		return nil, nil
	}
	storage := &bundle.ComposeStorage{External: []string{}}
	for i, written := range declared.External {
		source, err := view.str(written)
		if err != nil {
			return nil, fmt.Errorf("external[%d]: %w", i, err)
		}
		if source == "" {
			continue
		}
		if !path.IsAbs(source) {
			return nil, fmt.Errorf("external[%d]: host path %q is not absolute", i, source)
		}
		if err := checkExternal(c, source); err != nil {
			return nil, fmt.Errorf("external[%d]: %w", i, err)
		}
		storage.External = append(storage.External, path.Clean(source))
	}
	return storage, nil
}

// volumeOf reads one entry of `volumes`: source, target, ro, propagation,
// external.
// A source rendering empty drops the entry, which is how a mount is
// conditional.
func volumeOf(v any, view deployView) (bundle.Mount, error) {
	var mv bundle.Mount
	entry, ok := v.(map[string]any)
	if !ok {
		return mv, fmt.Errorf("%v is not a mapping of source, target, ro, propagation, external", v)
	}
	for key, val := range entry {
		switch key {
		case "source", "target", "propagation":
			s, ok := val.(string)
			if !ok {
				return mv, fmt.Errorf("%s: %v is not a string", key, val)
			}
			r, err := view.str(s)
			if err != nil {
				return mv, err
			}
			switch key {
			case "source":
				mv.Source = r
			case "target":
				mv.Target = r
			default:
				mv.Propagation = r
			}
		case "ro", "external":
			b, ok := val.(bool)
			if !ok {
				return mv, fmt.Errorf("%s: %v is not true or false", key, val)
			}
			if key == "ro" {
				mv.ReadOnly = b
			} else {
				mv.External = b
			}
		default:
			return mv, fmt.Errorf("unknown key %s", key)
		}
	}
	if mv.Source != "" && mv.Target == "" {
		return mv, errors.New("target is required")
	}
	return mv, privilege.CheckPropagation(mv.Propagation)
}

// envFileMode is the mode of one of env_files: only whoever starts the program
// reads it, unless files gives it another.
func envFileMode(written string) string { return cmp.Or(written, "0600") }

// fileMode is the mode a file is placed with: the one written, or 0644;
// for an executable file, with an execute bit wherever it has a read bit,
// so 0644 is 0755 and 0600 is 0700.
func fileMode(written string, executable bool) string {
	if written == "" {
		written = "0644"
	}
	if !executable {
		return written
	}
	m, err := strconv.ParseUint(written, 8, 32)
	if err != nil {
		return written
	}
	m |= (m & 0o444) >> 2
	return fmt.Sprintf("%04o", m)
}

func hasFile(files []bundle.File, name string) bool {
	return slices.ContainsFunc(files, func(f bundle.File) bool { return f.Path == name })
}
