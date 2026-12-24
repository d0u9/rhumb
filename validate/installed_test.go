package validate

import (
	"slices"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/internal/hostprogram"
	"github.com/d0u9/rhumb/internal/runmode"
	"github.com/d0u9/rhumb/internal/schedule"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

func TestRuleInstalledPrograms(t *testing.T) {
	container := func(name, service string) inventory.Instance {
		return inventory.Instance{ID: "host-a/" + name, Name: name, Service: service, Runtime: "docker"}
	}
	with := func(inst inventory.Instance, set func(*inventory.Instance)) inventory.Instance {
		set(&inst)
		return inst
	}
	dir := func(d string) func(*inventory.Instance) {
		return func(i *inventory.Instance) { i.Deploy = map[string]any{"dir": d} }
	}
	port := func(protocol string) func(*inventory.Instance) {
		return func(i *inventory.Instance) {
			i.Ports = inventory.Ports{"main": {Number: 53, Protocol: protocol}}
		}
	}
	deployments := containers(map[string]confgen.Container{
		"udp": publishing("main", "udp"), "both": publishing("main", "both"),
		"expression": {Defaults: map[string]any{"dir": "/srv/{{ (instance).name }}"}},
		"own":        {Compose: "compose.yaml"},
		"placed":     {Defaults: map[string]any{"dir": "/srv/placed"}},
	})
	network := []inventory.ContainerNetwork{{Name: "apps", Subnet: "172.29.0.0/24"}}
	for _, tc := range []struct {
		name  string
		insts []inventory.Instance
		nets  []inventory.ContainerNetwork
		want  []string
	}{
		{"one default directory", []inventory.Instance{container("a", "both"), container("b", "both")}, nil,
			[]string{`node "host-a": instance "host-a/a" and instance "host-a/b" are both installed in /srv/docker/both: give one a deploy.dir of its own`}},
		{"an empty dir is the node's, whatever the service's", []inventory.Instance{with(container("a", "placed"), dir("")), container("b", "placed")}, nil, nil},
		{"a dir that is no string", []inventory.Instance{with(container("a", "both"), func(i *inventory.Instance) { i.Deploy = map[string]any{"dir": 1} })}, nil,
			[]string{`instance "host-a/a": deploy dir: 1 is not a string`}},
		{"a directory each", []inventory.Instance{container("a", "both"), with(container("b", "both"), dir("/srv/b"))}, nil, nil},
		{"an expression", []inventory.Instance{container("a", "expression"), container("b", "expression")}, nil, nil},
		{"protocol of a host program", []inventory.Instance{{ID: "host-a/a", Name: "a", Service: "udp", Ports: inventory.Ports{"main": {Number: 53}}}}, nil,
			[]string{`instance "host-a/a": port "main" is tcp, and service "udp" listens on it as udp in deploy.yaml: write protocol: udp on the port`}},
		{"a port of a host program its service does not name", []inventory.Instance{{ID: "host-a/a", Name: "a", Service: "udp", Ports: inventory.Ports{"mian": {Number: 53}}}}, nil,
			[]string{`instance "host-a/a": port "mian" is not among the ports of service "udp" in deploy.yaml, which gives each its transport`}},
		{"a service that names no port", []inventory.Instance{{ID: "host-a/a", Name: "a", Service: "expression", Ports: inventory.Ports{"main": {Number: 53}}}}, nil, nil},
		{"protocol left out", []inventory.Instance{with(container("a", "udp"), port(""))}, nil,
			[]string{`instance "host-a/a": port "main" is tcp, and service "udp" listens on it as udp in deploy.yaml: write protocol: udp on the port`}},
		{"protocol agrees", []inventory.Instance{with(container("a", "udp"), port("udp"))}, nil, nil},
		{"both", []inventory.Instance{with(container("a", "both"), port(""))}, nil, nil},
		{"dials its own node", []inventory.Instance{
			with(container("a", "expression"), func(i *inventory.Instance) { i.Dials = map[string]string{"dns": "host-a/b:main"} }),
			with(container("b", "both"), port(""))}, nil,
			[]string{`instance "host-a/a" dials host-a/b:main at loopback, and its generated container has a network of its own: list a container network in the node's containers`}},
		{"dials over a container network", []inventory.Instance{
			with(container("a", "expression"), func(i *inventory.Instance) {
				i.Dials, i.Containers = map[string]string{"dns": "host-a/b:main"}, map[string]string{"apps": ""}
			}),
			with(container("b", "both"), func(i *inventory.Instance) { port("")(i); i.Containers = map[string]string{"apps": ""} })}, network, nil},
		{"own compose may share the node's network", []inventory.Instance{
			with(container("a", "own"), func(i *inventory.Instance) { i.Dials = map[string]string{"dns": "host-a/b:main"} }),
			with(container("b", "both"), port(""))}, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := installedContext(t, inventory.Node{ID: "host-a", Dirs: inventory.Dirs{Host: "/srv/apps", Container: "/srv/docker"}, Containers: tc.nets, Instances: tc.insts}, deployments)
			ruleInstalledPrograms(c)
			if got := messages(c.issues); !slices.Equal(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// Nothing stands for a directory no file writes, and two programs never share one,
// profiles of a device included.
func TestRuleInstalledPrograms_Dirs(t *testing.T) {
	deployments := containers(map[string]confgen.Container{"both": publishing("main", "both")})
	deployments["app"] = confgen.Deployment{Host: &hostprogram.Section{}}
	deployments["differs"] = confgen.Deployment{Host: &hostprogram.Section{Platforms: map[string]hostprogram.Program{"darwin": {}}}}
	for _, tc := range []struct {
		name string
		node inventory.Node
		want []string
	}{
		{"no directory for containers", inventory.Node{Dirs: inventory.Dirs{Host: "/srv/apps"}, Instances: []inventory.Instance{{ID: "host-a/a", Name: "a", Service: "both", Runtime: "docker"}}},
			[]string{`instance "host-a/a": nothing says where it is installed: write dirs.container on node "host-a", or dir in its deploy`}},
		{"no directory under systemd", inventory.Node{Platform: "linux/amd64", Instances: []inventory.Instance{{ID: "host-a/a", Name: "a", Service: "app"}}, Profiles: map[string]inventory.Profile{"x": {Runs: "app", Deploy: map[string]any{"dir": "/srv/x"}}}},
			[]string{`instance "host-a/a": nothing says where it is installed, and systemd runs no bundle from where it is unpacked: write dirs.host on node "host-a", or dir in its deploy`}},
		{"no directory under launchd", inventory.Node{Platform: "darwin/arm64", Instances: []inventory.Instance{{ID: "host-a/a", Name: "a", Service: "app"}}}, nil},
		{"a node that does not say its platform", inventory.Node{Instances: []inventory.Instance{{ID: "host-a/a", Name: "a", Service: "app"}}}, nil},
		{"a service that differs by platform", inventory.Node{Instances: []inventory.Instance{{ID: "host-a/a", Name: "a", Service: "differs"}}, Profiles: map[string]inventory.Profile{"x": {Runs: "differs"}}},
			[]string{`instance "host-a/a": service "differs" is written differently for some platforms: write platform on node "host-a"`,
				`node "host-a": profile "x": service "differs" is written differently for some platforms: write platform on node "host-a"`}},
		{"two processes of one service", inventory.Node{Dirs: inventory.Dirs{Host: "/srv/apps"}, Instances: []inventory.Instance{{ID: "host-a/a", Name: "a", Service: "app"}, {ID: "host-a/b", Name: "b", Service: "app"}}},
			[]string{`node "host-a": instance "host-a/a" and instance "host-a/b" are both installed in /srv/apps/app: give one a deploy.dir of its own`}},
		{"two profiles of one service", inventory.Node{Dirs: inventory.Dirs{Host: "/srv/apps"}, Profiles: map[string]inventory.Profile{"x": {Runs: "app"}, "y": {Runs: "app"}, "z": {Runs: "app", Deploy: map[string]any{"dir": "/srv/z"}}}},
			[]string{`node "host-a": profile "x" and profile "y" are both installed in /srv/apps/app: give one a deploy.dir of its own`}},
	} {
		tc.node.ID = "host-a"
		c := installedContext(t, tc.node, deployments)
		ruleInstalledPrograms(c)
		if got := messages(c.issues); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestCheckDirs(t *testing.T) {
	for _, tc := range []struct {
		dirs inventory.Dirs
		want string
	}{
		{inventory.Dirs{Host: "/a", Container: "/b", Commands: "~/bin"}, ""},
		{inventory.Dirs{Commands: "/usr/local/bin"}, ""},
		{inventory.Dirs{Host: "a"}, `dirs.host "a" is not an absolute path`},
		{inventory.Dirs{Container: "~/b"}, `dirs.container "~/b" is not an absolute path`},
		{inventory.Dirs{Commands: "bin"}, `dirs.commands "bin" is neither an absolute path nor one below ~/`},
	} {
		c := &checkContext{}
		c.checkDirs(inventory.Node{ID: "host-a", Dirs: tc.dirs})
		if got := strings.Join(messages(c.issues), "\n"); tc.want == "" && got != "" || !strings.Contains(got, tc.want) {
			t.Errorf("%+v: %q, want %q", tc.dirs, got, tc.want)
		}
	}
}

// A port on both transports takes both on its node, however its program runs.
func TestBindConflictsSeeBothTransports(t *testing.T) {
	for _, runtime := range []string{"docker", "host"} {
		t.Run(runtime, func(t *testing.T) { checkBothTransports(t, runtime) })
	}
}

func checkBothTransports(t *testing.T, runtime string) {
	t.Helper()
	c := installedContext(t, inventory.Node{ID: "host-a", Instances: []inventory.Instance{
		{ID: "host-a/a", Name: "a", Service: "both", Runtime: runtime, Bind: "0.0.0.0", Ports: inventory.Ports{"main": {Number: 53}}},
		{ID: "host-a/b", Name: "b", Service: "other", Bind: "0.0.0.0", Ports: inventory.Ports{"dns": {Number: 53, Protocol: "udp"}}},
	}}, containers(map[string]confgen.Container{"both": publishing("main", "both")}))
	ruleBindConflicts(c)
	want := []string{`node "host-a": host-a/a:main, host-a/b:dns bind the same address, port and protocol (0.0.0.0:53/udp)`}
	if got := messages(c.issues); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// containers is a deployment with each container section, and no host one.
func containers(sections map[string]confgen.Container) map[string]confgen.Deployment {
	out := map[string]confgen.Deployment{}
	for service, section := range sections {
		out[service] = confgen.Deployment{Shared: section.Shared, Container: &section}
	}
	return out
}

// publishing is a container section with these ports and transports.
func publishing(pairs ...string) confgen.Container {
	ports := map[string]string{}
	for i := 0; i < len(pairs); i += 2 {
		ports[pairs[i]] = pairs[i+1]
	}
	return confgen.Container{Shared: confgen.Shared{Ports: ports}}
}

func installedContext(t *testing.T, node inventory.Node, deployments map[string]confgen.Deployment) *checkContext {
	t.Helper()
	g := resolve.Resolve(&inventory.Root{Nodes: []inventory.Node{node}})
	manifests := map[string]confgen.Manifest{}
	model, err := derive.Derive(g, manifests)
	if err != nil {
		t.Fatal(err)
	}
	c := newCheckContext(g, manifests, nil, model, nil)
	c.deployments = deployments
	return c
}

// One process is one program: the transports of its members' ports are its
// service's, and what a member dials it dials.
func TestInstalledProcessSpeaksForItsMembers(t *testing.T) {
	c := installedContext(t, inventory.Node{ID: "host-a", Dirs: inventory.Dirs{Container: "/srv/docker"}, ProcessDecls: map[string]inventory.ProcessDecl{"p": {Service: "both"}}, Instances: []inventory.Instance{
		{ID: "host-a/x", Name: "x", Process: "p", Runtime: "docker", Ports: inventory.Ports{"a": {Number: 53}}, Dials: map[string]string{"web": "host-a/z:web"}},
		{ID: "host-a/y", Name: "y", Process: "p", Runtime: "docker", Ports: inventory.Ports{"b": {Number: 53, Protocol: "udp"}}},
		{ID: "host-a/z", Name: "z", Service: "other", Ports: inventory.Ports{"web": {Number: 80}}},
	}}, containers(map[string]confgen.Container{"both": publishing("a", "both", "b", "udp")}))
	c.manifests["both"] = confgen.Manifest{Template: "a.tmpl", Output: "a"}
	ruleProcesses(c)
	ruleInstalledPrograms(c)
	want := []string{
		`process "host-a/p": host-a/x:a and host-a/y:b both listen on 53/udp`,
		`instance "host-a/p" dials host-a/z:web at loopback, and its generated container has a network of its own: list a container network in the node's containers`,
	}
	if got := messages(c.issues); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// What an instance or a profile and its service each say rightly may not go
// together.
func TestRunTogether(t *testing.T) {
	every := map[string]any{"schedule": map[string]any{"every": "1h"}}
	hooked := hostprogram.Program{}
	hooked.Hooks.Start = []string{"/up"}
	deployments := map[string]confgen.Deployment{
		"kept":      {Shared: confgen.Shared{Mode: runmode.Mode{Restart: runmode.RestartAlways}}, Host: &hostprogram.Section{}, Container: &confgen.Container{}},
		"hooked":    {Host: &hostprogram.Section{Program: hooked}, Container: &confgen.Container{Setup: "setup.sh"}},
		"scheduled": {Shared: confgen.Shared{Schedule: &schedule.Schedule{Every: "1h"}}, Container: &confgen.Container{Compose: "c.yaml"}},
		"plain":     {Host: &hostprogram.Section{}, Container: &confgen.Container{}},
	}
	node := inventory.Node{ID: "host-a", Profiles: map[string]inventory.Profile{"p": {Runs: "hooked", Deploy: every}}}
	for _, i := range []inventory.Instance{
		{Name: "a", Service: "kept", Deploy: every},
		{Name: "b", Service: "hooked", Deploy: every},
		{Name: "c", Service: "hooked", Deploy: every, Runtime: "docker"},
		{Name: "d", Service: "scheduled", Runtime: "docker"},
		{Name: "e", Service: "plain", Deploy: every},
		{Name: "f", Service: "kept"},
		{Name: "g", Service: "kept", Deploy: map[string]any{"schedule": "daily"}}, // another rule's
	} {
		i.ID = "host-a/" + i.Name
		node.Instances = append(node.Instances, i)
	}
	c := installedContext(t, node, deployments)
	ruleRunTogether(c)
	got := messages(c.issues)
	want := []string{`instance "host-a/a"`, `instance "host-a/b"`, `instance "host-a/c"`, `instance "host-a/d"`, `node "host-a": profile "p"`}
	why := []string{"restart is for", "hooks and schedule", "setup and schedule", "run has to name", "hooks and schedule"}
	if len(got) != len(want) {
		t.Fatalf("got %q", got)
	}
	for i := range want {
		if !strings.HasPrefix(got[i], want[i]) || !strings.Contains(got[i], why[i]) {
			t.Errorf("got %q, want %s: %s", got[i], want[i], why[i])
		}
	}
}
