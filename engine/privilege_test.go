package engine

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// What a program may do reaches the manifest of a process and of a container alike,
// and not that of a service whose own compose file says it.
func TestPrivilegesOfAnInstance(t *testing.T) {
	const written = "capabilities: [CAP_NET_ADMIN]\nnew_privileges: false\nhost: {binary: {name: app, path: /app}, command: [/app]}\n"
	for _, tc := range []struct {
		name, container, runtime string
		want                     []string
	}{
		{"a process", "", "host", []string{"capabilities", "new_privileges"}},
		{"a container", "container: {defaults: {image: \"example:1\"}}\n", "docker", []string{"capabilities", "new_privileges"}},
		{"its own compose file", "container: {compose: tools/run.sh}\n", "docker", nil},
	} {
		root := treeRoot(t, treeContainer).RootPath
		for name, body := range map[string]string{
			"services/app/deploy.yaml": written + tc.container,
			"nodes/srv.yaml":           "id: srv\nhost: host-a\ndirs: {container: /srv/docker}\nruntime: " + tc.runtime + "\ninstances: [{id: app-01, service: app}]\n",
		} {
			if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		l, err := Load(root)
		if err != nil || len(l.Problems) > 0 {
			t.Fatal(tc.name, err, l.Problems)
		}
		if got := onlyManifest(t, Renderer{Data: l, RootPath: root}, "srv/app-01").Privileges.Written(); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
