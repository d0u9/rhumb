package engine

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/d0u9/rhumb/bundle"
)

// The manifest carries the program of its node's platform, and says which that is.
func TestHostProgramOfAPlatform(t *testing.T) {
	const written = "host: {binary: {name: app, path: /app}, command: [/app], platforms: {darwin: {binary: {name: app, path: /opt/app}}}}\n"
	for platform, want := range map[string]string{"linux/amd64": "/app", "darwin/arm64": "/opt/app"} {
		root := treeRoot(t, treeContainer).RootPath
		for name, body := range map[string]string{
			"services/app/deploy.yaml": written,
			"nodes/srv.yaml":           "id: srv\nhost: host-a\nplatform: " + platform + "\ninstances: [{id: app-01, service: app}]\n",
		} {
			if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		l, err := Load(root)
		if err != nil || len(l.Problems) > 0 {
			t.Fatal(err, l.Problems)
		}
		if got := onlyManifest(t, Renderer{Data: l, RootPath: root}, "srv/app-01").Host; got.Binary.Path != want || got.Platform != platform {
			t.Errorf("%s: %+v", platform, got)
		}
	}
}

// A process of the machine runs as an account of its node, whose gid may be 0, and
// its manifest carries that one alone.
func TestHostAccount(t *testing.T) {
	for _, tc := range []struct {
		deploy, want string
		account      bundle.Account
	}{
		{"{}", "", bundle.Account{}},
		{"{account: svc}", "svc", bundle.Account{UID: 1001, GID: 1001, Group: "svc"}},
		{"{account: admin}", "admin", bundle.Account{UID: 1002, GID: 0, Group: "wheel"}},
	} {
		root := treeRoot(t, treeContainer).RootPath
		for name, body := range map[string]string{
			"services/app/deploy.yaml": "host: {binary: {name: app, path: /app}, command: [/app]}\n",
			"nodes/srv.yaml": "id: srv\nhost: host-a\ndirs: {container: /srv/docker}\naccounts: {svc: {uid: 1001}, admin: {uid: 1002, gid: 0, group: wheel}}\n" +
				"instances:\n  - id: app-01\n    service: app\n    deploy: " + tc.deploy + "\n",
		} {
			if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		l, err := Load(root)
		if err != nil || len(l.Problems) > 0 {
			t.Fatal(err, l.Problems)
		}
		got := onlyManifest(t, Renderer{Data: l, RootPath: root}, "srv/app-01")
		var accounts map[string]bundle.Account
		if tc.want != "" {
			accounts = map[string]bundle.Account{tc.want: tc.account}
		}
		if got.Account != tc.want || !reflect.DeepEqual(got.Accounts, accounts) {
			t.Errorf("%s: %q, %v", tc.deploy, got.Account, got.Accounts)
		}
	}
}
