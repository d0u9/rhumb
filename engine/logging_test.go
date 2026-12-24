package engine

import (
	"reflect"
	"strings"
	"testing"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/internal/logging"
)

func TestContainerLoggingPrecedence(t *testing.T) {
	r, _ := identityRenderer(t, "../derive/testdata/caller-identity")
	const id = "host-b/gate-01"
	inst := *r.programByID(id)
	node, _ := r.Data.Resolved.Node("host-b", 0)
	node.Dirs.Container = "/srv/docker"
	nodeLogging := &logging.Logging{Driver: "json-file", Options: map[string]string{"max-file": "3"}}
	serviceLogging := map[string]any{"driver": "example-service", "options": map[string]any{"example": 2}}
	instanceLogging := map[string]any{"driver": "example-instance", "options": map[string]any{"label": "$EXAMPLE {{ literal }}"}}
	for _, tc := range []struct {
		name              string
		node              *logging.Logging
		service, instance map[string]any
		want              *logging.Logging
	}{
		{"absent", nil, nil, nil, nil},
		{"node", nodeLogging, nil, nil, nodeLogging},
		{"service", nodeLogging, serviceLogging, nil, &logging.Logging{Driver: "example-service", Options: map[string]string{"example": "2"}}},
		{"instance", nodeLogging, serviceLogging, instanceLogging, &logging.Logging{Driver: "example-instance", Options: map[string]string{"label": "$EXAMPLE {{ literal }}"}}},
		{"without options", nodeLogging, serviceLogging, map[string]any{"driver": "example-instance"}, &logging.Logging{Driver: "example-instance"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			node.Logging = tc.node
			docker := confgen.Container{Defaults: map[string]any{"image": "example:1"}}
			if tc.service != nil {
				docker.Defaults["logging"] = tc.service
			}
			inst.Deploy = nil
			if tc.instance != nil {
				inst.Deploy = map[string]any{"logging": tc.instance}
			}
			var manifest bundle.Manifest
			if err := r.containerFor(id, inst, node, docker, &manifest); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(manifest.Container.Logging, tc.want) {
				t.Errorf("logging = %+v, want %+v", manifest.Container.Logging, tc.want)
			}
			if tc.name == "node" {
				manifest.Container.Logging.Options["max-file"] = "5"
				if node.Logging.Options["max-file"] != "3" {
					t.Fatal("manifest modified authored node logging")
				}
			}
		})
	}
}

func TestOwnComposeDoesNotInheritLogging(t *testing.T) {
	r, _ := identityRenderer(t, "../derive/testdata/caller-identity")
	const id = "host-b/gate-01"
	inst := *r.programByID(id)
	node, _ := r.Data.Resolved.Node("host-b", 0)
	node.Dirs.Container = "/srv/docker"
	node.Logging = &logging.Logging{Driver: "json-file"}
	docker := confgen.Container{Compose: "custom.yaml"}
	manifest := bundle.Manifest{Files: []bundle.File{{Path: "custom.yaml"}}}
	inst.Deploy = nil
	if err := r.containerFor(id, inst, node, docker, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Container.Logging != nil {
		t.Fatalf("own compose inherited %+v", manifest.Container.Logging)
	}
	inst.Deploy = map[string]any{"logging": map[string]any{"driver": "json-file"}}
	if err := r.containerFor(id, inst, node, docker, &manifest); err == nil || !strings.Contains(err.Error(), "deploy takes only dir") {
		t.Fatalf("got %v", err)
	}
}
