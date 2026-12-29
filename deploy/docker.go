package deploy

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/template"

	"gopkg.in/yaml.v3"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/limits"
	"github.com/d0u9/rhumb/internal/platform"
	"github.com/d0u9/rhumb/internal/privilege"
	"github.com/d0u9/rhumb/internal/runmode"
)

// containerLayer is what manages a container's instance: the entries of its
// bundle, and of the instance's directory once installed. ctl comes first.
var containerLayer = []string{IdentityFile, bundle.ManifestFile, "compose.yaml", "compose.check.yaml", "files"}

type containerRuntime struct{}

func (containerRuntime) supports(m bundle.Manifest) bool { return m.Container != nil }

// deviceName is a network device as Linux names it, less the characters
// Docker reads as something else: a dot asks it for a VLAN device it makes
// itself.
var deviceName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,14}$`)

// checkContainer returns why no bundle can start m's container, or nil.
func checkContainer(m bundle.Manifest, opt Options) error {
	if m.Runtime != platform.Docker {
		return fmt.Errorf("runtime %s: a container bundle runs on %s only; start the exported files yourself", m.Runtime, platform.Docker)
	}
	if m.NetworkOf == platform.NodeNetwork && !platform.SharesKernel(m.Platform) {
		return fmt.Errorf("network_of: %s: a container uses its node's network on a Linux machine only, and this node is %s", m.NetworkOf, m.Platform)
	}
	for _, n := range m.Memberships {
		if !platform.SharesKernel(m.Platform) {
			return fmt.Errorf("network %s: a container is a member of a network on a Linux machine only, and this node is %s", n.Network, m.Platform)
		}
		if !deviceName.MatchString(n.Parent) {
			return fmt.Errorf("network %s: Docker cannot use the uplink device %q: a name is at most 15 letters, digits, - and _", n.Network, n.Parent)
		}
	}
	_, err := composeRestart(m)
	return cmp.Or(err, checkContainerMounts(m), checkContainerSchedule(m, opt), checkContainerLimits(m), m.CheckContainerAssets())
}

// checkContainerMounts returns why the machine of m cannot mount what its
// container asks for, or nil. A container on a machine that is not Linux runs in a
// virtual machine, which passes the files through and neither their owner nor what
// is mounted among them later.
func checkContainerMounts(m bundle.Manifest) error {
	virtual := !platform.SharesKernel(m.Platform)
	for _, mount := range m.Container.Mounts {
		if err := privilege.CheckPropagation(mount.Propagation); err != nil {
			return fmt.Errorf("mount at container path %s: %w", mount.Target, err)
		}
		if virtual && mount.Propagation != "" {
			return fmt.Errorf("mount at container path %s: propagation works on a Linux machine only, and this node is %s; leave it out", mount.Target, m.Platform)
		}
		if virtual && mount.Owner != "" {
			return fmt.Errorf("mount at container path %s: a container on %s sees no owner of the machine's files; leave owner out", mount.Target, m.Platform)
		}
	}
	return nil
}

// checkContainerSchedule returns why the service manager of m's machine cannot
// start its container at the times of its schedule, or nil. Docker has none.
func checkContainerSchedule(m bundle.Manifest, opt Options) error {
	if m.Schedule == nil {
		return nil
	}
	_, mgr, err := targetFor(m, opt)
	if err != nil {
		return fmt.Errorf("schedule: Docker has none, so the service manager of the machine keeps it: %w", err)
	}
	return cmp.Or(mgr.checkRun(m), mgr.checkJob(m.Container))
}

// composeRestart is the restart policy that keeps m's run mode, or why there is
// none. One policy says both what happens when a container ends and whether the
// daemon starts it as it starts itself, so not every pair has one.
func composeRestart(m bundle.Manifest) (string, error) {
	if err := m.Check(); err != nil {
		return "", err
	}
	restart := m.RestartOr()
	switch {
	case m.Schedule != nil:
		return "no", nil // whatever starts it, Docker does not.
	case m.Container.Compose != "":
		return "", nil // the service's own file says it.
	case m.Start == runmode.StartLogin:
		return "", errors.New("start: login is not supported by container bundles: the container runtime starts them, not a login; write boot or manual")
	case m.Manual() && restart == runmode.RestartAlways:
		return "", errors.New("start: manual with restart: always is not supported by container bundles: Docker starts such a container again whenever it starts itself; write restart: on-failure or never")
	case m.Manual() && restart == runmode.RestartNever:
		return "no", nil
	case m.Manual():
		return "on-failure", nil
	case restart != runmode.RestartAlways:
		return "", fmt.Errorf("restart: %s without start: manual is not supported by container bundles: Docker starts a container with itself only when it always starts it again; write restart: always or start: manual", restart)
	}
	// Unlike always, it leaves a container that was stopped by hand stopped.
	return "unless-stopped", nil
}

func (containerRuntime) build(m bundle.Manifest, src string, staged *stagedBundle, opt Options, prefix, tool string, sources buildSources) error {
	if err := checkReplace(staged.destination, m, Label(m, prefix), opt.Relabel); err != nil {
		return err
	}
	if err := checkContainer(m, opt); err != nil {
		return err
	}
	if m.Schedule != nil {
		m.Platform, _ = platformFor(m, opt) // checked above.
	}
	staged.managed = slices.Clone(containerLayer)
	return buildDocker(m, src, staged, prefix, tool, sources)
}

func (containerRuntime) describe(m bundle.Manifest, opt Options) Description {
	d := Description{Manager: "docker compose", Err: checkContainer(m, opt)}
	if d.Err != nil {
		return d
	}
	switch {
	case m.Schedule != nil:
		_, mgr, _ := targetFor(m, opt)
		prefix, err := labelPrefix(opt.LabelPrefix)
		if err != nil {
			d.Err = err
			return d
		}
		d.Plan = mgr.registrations(m, Label(m, prefix))
	case m.Manual():
		d.Plan = []string{"Starts only by ctl start"}
	case m.Container.Compose != "":
		d.Plan = []string{"Starts now, and as its own compose file says"}
	default:
		d.Plan = []string{"Starts now and with the container runtime"}
	}
	d.Plan = append(d.Plan, identityPlan(m)...)
	return d
}

// identityPlan is what a reader of m's plan has to know of whom its program runs as.
func identityPlan(m bundle.Manifest) []string {
	c, rights := m.Container, strings.Join(m.Capabilities, ", ")
	var plan []string
	if c.Superuser != "" {
		plan = append(plan, "May run as the container's superuser: "+c.Superuser)
	}
	switch {
	case c.Compose != "":
	case c.User == "" && c.Superuser == "":
		plan = append(plan, "Runs as the user of its image; ctl refuses one that is the superuser")
	case c.User == "" || rights == "":
	case m.NoNewPrivileges():
		plan = append(plan, "Runs as "+c.User+", which gets none of "+rights)
	default:
		plan = append(plan, "Runs as "+c.User+", which has "+rights+" only when the image passes that on")
	}
	return plan
}

// Compose is the compose file of a containerised instance: one project, one
// service, joined to networks that exist outside it. Every container rhumb
// starts is written this way, so a service's own knowledge is only what its
// manifest's container says.
func Compose(m bundle.Manifest) ([]byte, error) {
	doc, err := composeDoc(m)
	if err != nil {
		return nil, err
	}
	return encodeCompose(m, doc)
}

func encodeCompose(m bundle.Manifest, doc map[string]any) ([]byte, error) {
	var out bytes.Buffer
	out.WriteString("# Written by rhumb deploy for " + m.Node + "/" + m.Instance + ". Do not edit: rebuild.\n")
	var root yaml.Node
	if err := root.Encode(doc); err != nil {
		return nil, err
	}
	escapeInterpolation(&root)
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(&root); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// escapeInterpolation doubles every $ in the values below n. Compose expands
// $NAME in any value, never in a key, and nothing rhumb writes means that.
func escapeInterpolation(n *yaml.Node) {
	if n.Kind == yaml.ScalarNode {
		n.Value = strings.ReplaceAll(n.Value, "$", "$$")
	}
	for i, child := range n.Content {
		if n.Kind != yaml.MappingNode || i%2 == 1 {
			escapeInterpolation(child)
		}
	}
}

// CheckService is the service of a check's compose file.
const CheckService = "check"

// CheckCompose is the compose file a check runs from: the instance's
// container as Compose writes it, with every file of the bundle read from
// stage — a directory laid out as the instance's — and nothing writable:
// each mount and named volume read-only, no network, no port, none
// but the capabilities of checkPrivileges, and the check command as what it runs. It joins the
// instance's compose project, so a named volume is the instance's own.
//
// State another mount lies inside is left out. The inner mount needs a mount
// point, which the state may not hold yet and a check may not create there;
// without the state, it is made in the throwaway container's own filesystem.
// The declared mounts alone decide, so a first install and a reinstall run the
// same check.
func CheckCompose(m bundle.Manifest, stage string) ([]byte, error) {
	c := m.Container
	if c == nil || len(c.Check) == 0 {
		return nil, fmt.Errorf("%s/%s: the manifest has no check", m.Node, m.Instance)
	}
	bundle := map[string]bool{}
	for _, f := range m.Files {
		if f.Place != "" && !path.IsAbs(f.Place) {
			bundle[path.Join(c.Dir, f.Place)] = true
		}
	}
	for _, asset := range c.Assets {
		if mount, ok := c.AssetMount(asset.Destination); ok {
			bundle[mount.Source] = true
		}
	}
	holdsBundle := func(src string) bool {
		for p := range bundle {
			if p == src || strings.HasPrefix(p, src+"/") {
				return true
			}
		}
		return false
	}
	unchecked := uncheckedState(c)
	cm := m.Clone()
	cc := cm.Container
	cc.Dir = stage
	cc.Mounts = nil
	for _, mt := range c.Mounts {
		if mt.AllowEmpty || holdsBundle(mt.Source) {
			mt.Source = path.Join(stage, strings.TrimPrefix(mt.Source, c.Dir+"/"))
		} else if mt.State && slices.Contains(unchecked, mt.Target) {
			continue
		}
		mt.ReadOnly = true
		mt.Propagation = ""
		cc.Mounts = append(cc.Mounts, mt)
	}
	maps.DeleteFunc(cc.Volumes, func(_, target string) bool { return slices.Contains(unchecked, target) })
	cc.Superuser = "" // A check gains no rights as it runs.
	cc.Privileges = &privilege.Container{SecurityOpt: c.Privileges.Labels()}
	cm.Privileges = checkPrivileges(m.Privileges)
	cm.Ports = nil
	cm.Networks, cm.Memberships = nil, nil
	doc, err := composeDoc(cm)
	if err != nil {
		return nil, err
	}
	services := doc["services"].(map[string]any)
	svc := services[c.Name].(map[string]any)
	delete(services, c.Name)
	for _, key := range []string{"container_name", "restart", "stop_grace_period"} {
		delete(svc, key)
	}
	svc["network_mode"] = "none"
	svc["entrypoint"] = c.Check[:1]
	delete(svc, "command")
	if len(c.Check) > 1 {
		svc["command"] = c.Check[1:]
	}
	if vols, ok := svc["volumes"].([]any); ok {
		for _, v := range vols {
			vm := v.(map[string]any)
			if vm["type"] == "volume" {
				vm["read_only"] = true
			} else if c.InRuntime(vm["source"].(string)) {
				vm["bind"] = map[string]any{"selinux": sharedLabel}
			}
		}
	}
	services[CheckService] = svc
	return encodeCompose(m, doc)
}

// defaultCapabilities are those Docker gives a container that asks for none, as
// its documentation of docker run lists them, by the kernel's names.
var defaultCapabilities = []string{
	"CAP_AUDIT_WRITE", "CAP_CHOWN", "CAP_DAC_OVERRIDE", "CAP_FOWNER", "CAP_FSETID", "CAP_KILL", "CAP_MKNOD",
	"CAP_NET_BIND_SERVICE", "CAP_NET_RAW", "CAP_SETFCAP", "CAP_SETGID", "CAP_SETPCAP", "CAP_SETUID", "CAP_SYS_CHROOT",
}

// checkPrivileges is what the check of a program with p may do: no more than the
// program, so that it does not pass where the program fails, and no more than
// any container, so that it cannot undo its read-only mounts.
func checkPrivileges(p privilege.Privileges) privilege.Privileges {
	out := privilege.Privileges{Drop: p.Drop}
	if p.Drop.All() {
		for _, name := range p.Capabilities {
			if slices.Contains(defaultCapabilities, name) {
				out.Capabilities = append(out.Capabilities, name)
			}
		}
	}
	return out
}

// uncheckedState lists the container paths of the state a check leaves out:
// a directory or a named volume with another mount inside it. Paths are
// compared as declared, by whole elements and case-sensitively whatever the
// machine's own filesystem does.
func uncheckedState(c *bundle.Container) []string {
	volumes := slices.Sorted(maps.Values(c.Volumes))
	mounted, state := slices.Clone(volumes), volumes
	for _, mt := range c.Mounts {
		mounted = append(mounted, mt.Target)
		if mt.State {
			state = append(state, mt.Target)
		}
	}
	return slices.DeleteFunc(state, func(target string) bool {
		return !slices.ContainsFunc(mounted, func(t string) bool {
			return strings.HasPrefix(path.Clean(t), path.Clean(target)+"/")
		})
	})
}

func composeDoc(m bundle.Manifest) (map[string]any, error) {
	c := m.Container
	if c == nil {
		return nil, fmt.Errorf("%s/%s: the manifest has no container", m.Node, m.Instance)
	}
	svc := composeService(c)
	restart, err := composeRestart(m)
	if err != nil {
		return nil, err
	}
	svc["restart"] = restart
	svc["stop_grace_period"] = strconv.Itoa(m.StopSeconds()) + "s"
	maps.Copy(svc, composeLimits(m.Limits))
	if volumes := composeVolumes(c); len(volumes) > 0 {
		svc["volumes"] = volumes
	}
	networks, err := composeReach(m, svc)
	if err != nil {
		return nil, err
	}

	maps.Copy(svc, composePrivileges(m))

	doc := map[string]any{"services": map[string]any{c.Name: svc}}
	if len(networks) > 0 {
		doc["networks"] = networks
	}
	if len(c.Volumes) > 0 {
		named := make(map[string]any, len(c.Volumes))
		for name := range c.Volumes {
			named[name] = map[string]any{}
		}
		doc["volumes"] = named
	}
	return doc, nil
}

func composeService(c *bundle.Container) map[string]any {
	svc := map[string]any{
		"container_name": c.Name,
		"hostname":       c.Hostname,
		"image":          c.Image,
		// ctl pulls before it reviews the image's storage; compose never does.
		"pull_policy": "never",
	}
	if c.Entrypoint != nil {
		svc["entrypoint"] = c.Entrypoint
	}
	if c.Command != nil {
		svc["command"] = *c.Command
	}
	if c.Logging != nil {
		svc["logging"] = c.Logging
	}
	if c.User != "" {
		svc["user"] = c.User
	}
	if len(c.DNS) > 0 {
		svc["dns"] = c.DNS
	}
	if len(c.EnvFiles) > 0 {
		var files []string
		for _, f := range c.EnvFiles {
			files = append(files, path.Join(c.Dir, f))
		}
		svc["env_file"] = files
	}
	if len(c.Environment) > 0 {
		svc["environment"] = c.Environment
	}

	return svc
}

// composePrivileges is what m's program may do, as keys of a compose service.
// Compose leaves out the CAP_ of a capability.
func composePrivileges(m bundle.Manifest) map[string]any {
	keys := map[string]any{}
	short := func(names []string) []string {
		out := make([]string, len(names))
		for i, name := range names {
			out[i] = strings.TrimPrefix(name, "CAP_")
		}
		return out
	}
	if len(m.Capabilities) > 0 {
		keys["cap_add"] = short(m.Capabilities)
	}
	if m.Drop.All() {
		keys["cap_drop"] = []string{"ALL"}
	} else if len(m.Drop) > 0 {
		keys["cap_drop"] = short(m.Drop)
	}
	own := cmp.Or(m.Container.Privileges, &privilege.Container{})
	security := slices.Clone(own.SecurityOpt)
	if m.NoNewPrivileges() {
		security = append(security, "no-new-privileges:true")
	}
	if len(security) > 0 {
		keys["security_opt"] = security
	}
	if len(own.Devices) > 0 {
		keys["devices"] = own.Devices
	}
	if len(own.Sysctls) > 0 {
		keys["sysctls"] = own.Sysctls
	}
	if len(own.Tmpfs) > 0 {
		keys["tmpfs"] = own.Tmpfs
	}
	if own.ReadOnly {
		keys["read_only"] = true
	}
	return keys
}

func composeVolumes(c *bundle.Container) []any {
	var volumes []any
	for _, mt := range c.Mounts {
		v := map[string]any{"type": "bind", "source": mt.Source, "target": mt.Target}
		if mt.ReadOnly {
			v["read_only"] = true
		}
		bind := map[string]any{}
		if mt.Propagation != "" {
			bind["propagation"] = mt.Propagation
		}
		if c.InRuntime(mt.Source) {
			bind["selinux"] = sharedLabel
		}
		if len(bind) > 0 {
			v["bind"] = bind
		}
		volumes = append(volumes, v)
	}
	for _, name := range slices.Sorted(maps.Keys(c.Volumes)) {
		volumes = append(volumes, map[string]any{"type": "volume", "source": name, "target": c.Volumes[name]})
	}
	return volumes
}

// composeReach writes into svc how the container is reached: on the machine's
// network, or on networks of its own with what is published of it. It returns the
// networks the file names.
func composeReach(m bundle.Manifest, svc map[string]any) (map[string]any, error) {
	if m.NetworkOf == platform.NodeNetwork {
		svc["network_mode"] = "host"
		return nil, nil
	}
	ports, err := composePorts(m)
	if err != nil {
		return nil, err
	}
	if len(ports) > 0 {
		svc["ports"] = ports
	}
	joins, networks := composeNetworks(m)
	if len(joins) > 0 {
		svc["networks"] = joins
	}
	return networks, nil
}

func composePorts(m bundle.Manifest) ([]string, error) {
	var ports []string
	for _, p := range m.Ports {
		host := p.Port
		if p.HostPort != 0 {
			host = p.HostPort
		}
		var protos []string
		switch p.Transport {
		case "tcp", "udp":
			protos = []string{p.Transport}
		case "both":
			protos = []string{"tcp", "udp"}
		default:
			return nil, fmt.Errorf("%s/%s: port %s has no transport", m.Node, m.Instance, p.Name)
		}
		for _, addr := range p.Bind {
			if strings.Contains(addr, ":") {
				addr = "[" + addr + "]"
			}
			for _, proto := range protos {
				ports = append(ports, fmt.Sprintf("%s:%d:%d/%s", addr, host, p.Port, proto))
			}
		}
	}
	return ports, nil
}

// announcedIPv6 is the settings of one interface that takes its IPv6 addresses
// and routes from router advertisements. Docker disables IPv6 on an interface
// whose network has no IPv6 subnet, and puts the interface's name for IFNAME.
// The last one accepts announced routes to other prefixes, of up to 64 bits,
// which the kernel ignores by default: a router that is not the default one,
// such as a Thread border router, announces the network behind it so.
const announcedIPv6 = "net.ipv6.conf.IFNAME.disable_ipv6=0," +
	"net.ipv6.conf.IFNAME.accept_ra=1," +
	"net.ipv6.conf.IFNAME.accept_ra_rt_info_max_plen=64"

func composeNetworks(m bundle.Manifest) (map[string]any, map[string]any) {
	joins := map[string]any{}
	networks := map[string]any{}
	for _, n := range m.Networks {
		join := map[string]any{"aliases": []string{m.Instance}}
		if n.Address != "" {
			join["ipv4_address"] = n.Address
		}
		joins[n.Name] = join
		networks[n.Name] = map[string]any{"external": true, "name": n.Name}
	}
	for _, n := range m.Memberships {
		// The default route leads to this network, so what the program
		// sends by multicast leaves there and not on a container network.
		join := map[string]any{"ipv4_address": n.IP, "mac_address": n.MAC, "gw_priority": 1}
		if n.IPv6 {
			join["driver_opts"] = map[string]string{"com.docker.network.endpoint.sysctls": announcedIPv6}
		}
		joins[n.Network] = join
		networks[n.Network] = map[string]any{"external": true, "name": n.Network}
	}
	return joins, networks
}

// ctlOwnName says whether name is one ctl keeps for itself in the instance's
// directory. Case does not count: a filesystem may ignore it.
func ctlOwnName(name, tool string) bool {
	return strings.HasPrefix(strings.ToLower(name), "."+strings.ToLower(tool)+"-")
}

// buildDocker writes the bundle of a containerised instance: its files, the
// compose file, and a ctl that installs them into the container's directory
// and starts it. The bundle is only the carrier; what runs lives in that
// directory, so the bundle can be rebuilt or deleted freely.
func buildDocker(m bundle.Manifest, src string, staged *stagedBundle, prefix, tool string, sources buildSources) error {
	dst := staged.payload
	for _, f := range m.Files {
		// An absolute place may lead back into the instance's directory.
		place := f.Place
		if m.Container != nil {
			place = strings.TrimPrefix(place, m.Container.Dir+"/")
		}
		if ctlOwnName(f.Path, tool) || ctlOwnName(place, tool) {
			return fmt.Errorf("%s/%s: output %s: names beginning .%s- are ctl's own in the instance's directory", m.Node, m.Instance, f.Path, tool)
		}
		if first, _, _ := strings.Cut(place, "/"); first != "" && slices.ContainsFunc(containerLayer, func(name string) bool { return strings.EqualFold(name, first) }) {
			return fmt.Errorf("%s/%s: output %s: %s is the bundle's own in the instance's directory", m.Node, m.Instance, f.Path, first)
		}
	}
	if err := os.Mkdir(filepath.Join(dst, "files"), 0700); err != nil {
		return err
	}
	for _, f := range m.Files {
		from, to := filepath.Join(src, f.Path), filepath.Join(dst, "files", f.Path)
		copied := func() error { return copyFile(from, to, 0o600) }
		if slices.Contains(m.Container.EnvFiles, f.Place) {
			copied = func() error { return copyEnvFile(from, to) }
		}
		if err := copied(); err != nil {
			return err
		}
	}
	plan, err := stageContainerAssets(m, dst, sources)
	if err != nil {
		return err
	}
	staged.assets = plan.assets
	m.Files = append(slices.Clone(m.Files), plan.files...)
	compose, err := containerCompose(m, src, plan.fingerprint)
	if err != nil {
		return err
	}
	if err := copyFile(filepath.Join(src, bundle.ManifestFile), filepath.Join(dst, bundle.ManifestFile), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dst, "compose.yaml"), compose, 0o600); err != nil {
		return err
	}
	if m.Container != nil && len(m.Container.Check) > 0 {
		check, err := CheckCompose(m, path.Join(m.Container.Dir, "."+tool+"-next"))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dst, "compose.check.yaml"), check, 0o600); err != nil {
			return err
		}
	}
	if err := plan.seal(dst, len(m.Container.Check) > 0); err != nil {
		return err
	}
	ctl, err := renderDockerCtlWithAssets(m, prefix, tool, plan)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dst, "ctl"), ctl, 0o755)
}

var dockerCtlTemplate = template.Must(template.New("ctl").Funcs(template.FuncMap{"q": shQuote, "storage": storageScript, "join": func(items []string) string { return strings.Join(items, ", ") }}).Parse(callerShell + runStateShell + optionShell + systemPathShell + dockerShell + dockerConfineShell + accessShell + openFilesShell + dockerLimitShell + checksumShell + assetShell + baseToolShell + ctlDocker))

func renderDockerCtl(m bundle.Manifest, prefix, tool string) ([]byte, error) {
	return renderDockerCtlWithAssets(m, prefix, tool, containerAssetPlan{})
}

func renderDockerCtlWithAssets(m bundle.Manifest, prefix, tool string, assets containerAssetPlan) ([]byte, error) {
	type place struct{ From, To, Mode string }
	var places []place
	for _, f := range m.Files {
		if to := m.Container.PlaceOf(f); to != "" {
			places = append(places, place{From: f.Path, To: to, Mode: f.Mode})
		}
	}
	type create struct {
		Dir, Mode string
		State     bool
	}
	var creates []create
	var stagedDirs, preservedDirs []string
	for _, mt := range m.Container.Mounts {
		if mt.Create {
			made := create{Dir: mt.Source, State: mt.State}
			if !mt.State {
				made.Mode = configDirMode(mt)
			}
			creates = append(creates, made)
		}
		if mt.AllowEmpty {
			stagedDirs = append(stagedDirs, strings.TrimPrefix(mt.Source, m.Container.Dir+"/"))
			preservedDirs = append(preservedDirs, shQuote(mt.Source))
		}
	}
	for _, dir := range assets.dirs {
		stagedDirs = append(stagedDirs, dir)
	}
	slices.SortFunc(creates, func(a, b create) int { return cmp.Compare(a.Dir, b.Dir) })
	var kept, record []string
	for _, p := range places {
		kept = append(kept, shQuote(p.To))
		record = append(record, shQuote(strings.TrimPrefix(p.To, m.Container.Dir+"/")))
	}
	rawRuntime := slices.ContainsFunc(m.Files, func(f bundle.File) bool { return strings.HasPrefix(f.Path, bundle.RuntimeDir+"/") })
	type owner struct{ Source, Rel, Owner, Line string }
	var owners []owner
	for _, mt := range m.Container.Mounts {
		if mt.Owner == "" {
			continue
		}
		rel := strings.TrimPrefix(mt.Source, m.Container.Dir+"/")
		owners = append(owners, owner{Source: mt.Source, Rel: rel, Owner: mt.Owner, Line: fmt.Sprintf("  %s -> %s  owner %s", rel, mt.Target, mt.Owner)})
	}
	type staged struct{ From, Rel, Mode string }
	var stagedFiles []staged
	for _, p := range places {
		if rel, ok := strings.CutPrefix(p.To, m.Container.Dir+"/"); ok {
			stagedFiles = append(stagedFiles, staged{From: p.From, Rel: rel, Mode: p.Mode})
		}
	}
	job, err := containerJob(m, prefix, tool)
	if err != nil {
		return nil, err
	}
	reload, restartOn := rereading(m)
	var out bytes.Buffer
	err = dockerCtlTemplate.Execute(&out, map[string]any{
		"AssetDirs": assets.dirs, "AssetDigest": assets.indexDigest, "AssetCount": assets.count, "AssetIndex": path.Join("files", assetChecksums),
		"Staged": stagedFiles, "StagedDirs": stagedDirs, "Owners": owners, "RestartOn": restartOn,
		"PreservedDirs": strings.Join(preservedDirs, "|"),
		"Tool":          tool, "Writer": toolWriter(tool), "RuntimeDir": bundle.RuntimeDir,
		"MinDocker": minDocker, "MinCompose": minCompose,
		"M": m, "Needed": slices.Concat(m.Networks, m.Gateways), "C": m.Container, "Label": Label(m, prefix), "Places": places, "Creates": creates,
		"Kept": keptPattern(kept), "RecordList": strings.Join(record, " "), "LayerList": strings.Join(containerLayer, " "), "RawRuntime": rawRuntime,
		"Job": string(job), "Schedule": m.Schedule != nil, "ScheduleText": scheduleText(m),
		"Manual": m.Manual(), "Restart": restartOf(m), "Settle": settleSeconds,
		"Reload": reload, "Confine": confinementOf(m), "Access": accessOf(m), "Digest": m.Schedule != nil || assets.indexDigest != "",
		"Limits": dockerLimits(m.Limits), "MilliCPU": limits.MilliCPU,
		"CheckLine": strings.Join(m.Container.Check, " "), "UncheckedState": uncheckedState(m.Container),
	})
	return out.Bytes(), err
}

// rereading is what makes a running container read its new files: the command
// that tells it to, and the case pattern of the outputs that restart it. One on
// a schedule has neither, since each run reads its files anew.
func rereading(m bundle.Manifest) (reload, restartOn string) {
	if m.Schedule != nil {
		return "", ""
	}
	var patterns []string
	for _, e := range m.Container.RestartOn {
		pattern := shQuote(e)
		if strings.HasSuffix(e, "/") {
			pattern += "*"
		}
		patterns = append(patterns, pattern)
	}
	return strings.Join(quoteAll(m.Container.Reload), " "), strings.Join(patterns, "|")
}

// containerJob is the shell with which ctl has the service manager start m at
// the times of its schedule, after the PATH of that manager's own programs, or
// empty without one.
func containerJob(m bundle.Manifest, prefix, tool string) ([]byte, error) {
	if m.Schedule == nil {
		return nil, nil
	}
	mgr, err := managerFor(m.Platform, m.ServiceManager)
	if err != nil {
		return nil, err
	}
	shell, err := mgr.job(newJobCtl(m, Label(m, prefix), tool, mgr))
	return append([]byte("SYSTEM_PATH="+shQuote(mgr.systemPath())+"\n"), shell...), err
}

// keptPattern is the case pattern matching every path in kept, or none: a
// path is never empty, and an empty pattern would not parse.
func keptPattern(kept []string) string {
	if len(kept) == 0 {
		return "''"
	}
	return strings.Join(kept, "|")
}

func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func quoteAll(args []string) []string {
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = shQuote(a)
	}
	return out
}

// containerAssetPlan holds the generated placements and verified archive receipt.
type containerAssetPlan struct {
	assets                   []ResolvedAsset
	files                    []bundle.File
	dirs                     []string
	fingerprint, indexDigest string
	count                    int
	index                    assetIndex
}

func containerCompose(m bundle.Manifest, src, fingerprint string) ([]byte, error) {
	if m.Container.Compose != "" {
		return os.ReadFile(filepath.Join(src, m.Container.Compose))
	}
	if fingerprint == "" {
		return Compose(m)
	}
	doc, err := composeDoc(m)
	if err != nil {
		return nil, err
	}
	svc := doc["services"].(map[string]any)[m.Container.Name].(map[string]any)
	svc["labels"] = map[string]string{"org.rhumb.assets": fingerprint}
	return encodeCompose(m, doc)
}

func stageContainerAssets(m bundle.Manifest, root string, sources buildSources) (containerAssetPlan, error) {
	var p containerAssetPlan
	if err := m.CheckContainerAssets(); err != nil {
		return p, err
	}
	if len(m.Container.Assets) == 0 {
		return p, nil
	}
	var err error
	filesRoot := filepath.Join(root, "files")
	p.assets, err = stageAssets(m.Container.Assets, filesRoot, sources.releases, sources.assets)
	if err != nil {
		return p, err
	}
	for _, a := range m.Container.Assets {
		mount, _ := m.Container.AssetMount(a.Destination)
		if err := p.collect(filesRoot, a.Destination, cmp.Or(mount.FileMode, "0644")); err != nil {
			return p, err
		}
	}
	if err := writeAssetReceipt(filesRoot, p.assets); err != nil {
		return p, err
	}
	p.index, err = indexAssetTree(root)
	if err != nil {
		return p, err
	}
	p.fingerprint = p.assetFingerprint()
	return p, nil
}

func (p *containerAssetPlan) collect(root, dest, mode string) error {
	return fs.WalkDir(os.DirFS(root), dest, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		place := bundle.RuntimePath(name)
		if entry.IsDir() {
			p.dirs = append(p.dirs, place)
			return nil
		}
		p.files = append(p.files, bundle.File{Path: name, Place: place, Mode: mode})
		return nil
	})
}

// assetFingerprint covers only the resolved archive identity and final
// installed asset files, so unrelated rendered outputs do not recreate it.
func (p containerAssetPlan) assetFingerprint() string {
	hash := sha256.New()
	fmt.Fprintln(hash, p.index[path.Join("files", assetReceipt)])
	for _, f := range p.files {
		fmt.Fprintf(hash, "%s %s %s\n", f.Mode, p.index[path.Join("files", f.Path)], f.Path)
	}
	return fmt.Sprintf("%x", hash.Sum(nil))
}

func (p *containerAssetPlan) seal(root string, check bool) error {
	if len(p.assets) == 0 {
		return nil
	}
	controls := []string{bundle.ManifestFile, "compose.yaml"}
	if check {
		controls = append(controls, "compose.check.yaml")
	}
	for _, name := range controls {
		if err := p.index.add(root, name); err != nil {
			return err
		}
	}
	var err error
	p.indexDigest, p.count, err = p.index.write(root, path.Join("files", assetChecksums))
	return err
}
