package privilege

import (
	"os/exec"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestPrivilegeHasNoRhumbDependencies(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v: %s", err, out)
	}
	for dep := range strings.FieldsSeq(string(out)) {
		if strings.HasPrefix(dep, "github.com/d0u9/rhumb/") && dep != "github.com/d0u9/rhumb/internal/privilege" {
			t.Errorf("privilege imports %s", dep)
		}
	}
}

func TestPrivileges(t *testing.T) {
	for _, tc := range []struct{ written, want string }{
		{"{}", ""},
		{"{capabilities: [CAP_NET_ADMIN], drop_capabilities: all, new_privileges: false}", ""},
		{"{drop_capabilities: [CAP_CHOWN]}", ""},
		{"{capabilities: [CAP_NET_BIND_SERVCE]}", `"CAP_NET_BIND_SERVCE" is not the name of a capability`},
		{"{capabilities: [CAP_CAP_CHOWN]}", "is not the name of a capability"},
		{"{capabilities: []}", "capabilities: names none"},
		{"{drop_capabilities: []}", "drop_capabilities: names none"},
		{"{capabilities: [NET_ADMIN]}", `capabilities: "NET_ADMIN" is not the name of a capability`},
		{"{capabilities: [CAP_A B]}", "is not the name of a capability"},
		{"{capabilities: [CAP_CHOWN, CAP_CHOWN]}", "CAP_CHOWN is listed twice"},
		{"{drop_capabilities: [chown]}", `drop_capabilities: "chown" is not the name`},
		{"{drop_capabilities: [all]}", "neither all nor a list"},
		{"{drop_capabilities: ALL}", "neither all nor a list"},
		{"{drop_capabilities: {a: b}}", "neither all nor a list"},
		{"{capabilities: [CAP_CHOWN], drop_capabilities: [CAP_CHOWN]}", "CAP_CHOWN is in both"},
		{"{new_privileges: true}", "new_privileges: write false"},
	} {
		var p Privileges
		err := yaml.Unmarshal([]byte(tc.written), &p)
		if err == nil {
			err = p.Check()
		}
		checkError(t, tc.written, err, tc.want)
		if err != nil {
			continue
		}
		data, err := yaml.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		var again Privileges
		if err := yaml.Unmarshal(data, &again); err != nil || strings.Join(again.Written(), " ") != strings.Join(p.Written(), " ") || again.Drop.All() != p.Drop.All() || again.Fixed() != p.Fixed() {
			t.Errorf("%s reads back as %+v from %s (%v)", tc.written, again, data, err)
		}
	}
}

func TestCheckSuperuser(t *testing.T) {
	all := Privileges{Drop: Drop{All}}
	for _, tc := range []struct {
		reason string
		rights Privileges
		want   string
	}{
		{"", Privileges{}, ""},
		{"it changes its user", all, ""},
		{" ", all, NoReason},
		{"one\ntwo", all, NoReason},
		{"it changes its user", Privileges{}, "write drop_capabilities: all"},
		{"it changes its user", Privileges{Drop: Drop{"CAP_CHOWN"}}, "write drop_capabilities: all"},
	} {
		checkError(t, tc.reason, CheckSuperuser(tc.reason, tc.rights), tc.want)
	}
}

func TestContainer(t *testing.T) {
	for _, tc := range []struct{ written, want string }{
		{`{devices: [/dev/net/tun, "/dev/a:/dev/b:rw", vendor.example.com/gpu=all], sysctls: {net.ipv4.ip_forward: 1}, read_only: true, tmpfs: ["/run:size=1m"], security_opt: [seccomp=unconfined, "label:disable"]}`, ""},
		{"{cap_add: [NET_ADMIN]}", "privileges.cap_add is no longer read; write it at the top level of the file as capabilities"},
		{"{cap_drop: [ALL]}", "as drop_capabilities, as all"},
		{"{security_opt: [no-new-privileges]}", "write new_privileges: false"},
		{`{security_opt: ["no-new-privileges:true"]}`, "write new_privileges: false"},
		{"{security_opt: [seccomp]}", `"seccomp" is not NAME=VALUE`},
		{"{read_only: }", "privileges.read_only: is empty"},
		{"{privileged: true}", "privileges.privileged: not one of devices"},
		{"{devices: [dev/x]}", `"dev/x" is neither`},
		{"{tmpfs: [run]}", `"run" does not begin with a path`},
		{"{tmpfs: /run}", "cannot unmarshal"},
		{"{read_only: maybe}", "cannot unmarshal"},
	} {
		var c Container
		err := yaml.Unmarshal([]byte(tc.written), &c)
		if err == nil {
			err = c.Check()
		}
		checkError(t, tc.written, err, tc.want)
	}
}

func checkError(t *testing.T, what string, err error, want string) {
	t.Helper()
	if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
		t.Errorf("%s: got %v, want %q", what, err, want)
	}
}

// Linux has had 41 since 5.9.
func TestKernelCapabilities(t *testing.T) {
	if len(kernelCapabilities) != 41 || !slices.IsSorted(kernelCapabilities) || len(slices.Compact(slices.Clone(kernelCapabilities))) != 41 {
		t.Errorf("%d: %v", len(kernelCapabilities), kernelCapabilities)
	}
}
