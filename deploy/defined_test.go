package deploy

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/hostprogram"
	"github.com/d0u9/rhumb/internal/privilege"
	"github.com/d0u9/rhumb/internal/schedule"
)

// defined puts the definition of src's service, defs/<service>.yaml in the form
// a manifest carries, and the files of defs/<service>/, into the export src, as
// the engine does from a deploy.yaml. It returns src.
func defined(t *testing.T, src, defs string) string {
	t.Helper()
	m, err := bundle.Read(src)
	if err != nil {
		t.Fatal(err)
	}
	s := definitionOf(t, m.Service, defs)
	m.Host, m.Privileges = &s.Service, s.Privileges
	if s.Schedule != nil {
		m.Schedule = s.Schedule
	}
	files, err := os.ReadDir(filepath.Join(defs, m.Service))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	for _, f := range files {
		m.Host.Ships = append(m.Host.Ships, f.Name())
		if err := copyFile(filepath.Join(defs, m.Service, f.Name()), filepath.Join(src, hostprogram.ShipsDir, f.Name()), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	data, err := bundle.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, filepath.Join(src, bundle.ManifestFile), data, 0o600)
	return src
}

// installedIn is src with its bundle installed in root, as a node's dirs.host says.
func installedIn(t *testing.T, src, root string) string {
	t.Helper()
	m, err := bundle.Read(src)
	if err != nil {
		t.Fatal(err)
	}
	m.Dir, m.DirRoot = filepath.Join(root, m.Service), root
	data, err := bundle.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, filepath.Join(src, bundle.ManifestFile), data, 0o600)
	return src
}

func definition(t *testing.T, service, defs string) *hostprogram.Service {
	t.Helper()
	return &definitionOf(t, service, defs).Service
}

// writtenDefinition is a host program's definition as these tests write one.
type writtenDefinition struct {
	hostprogram.Service  `yaml:",inline"`
	privilege.Privileges `yaml:",inline"`
	Schedule             *schedule.Schedule `yaml:"schedule"`
}

func definitionOf(t *testing.T, service, defs string) *writtenDefinition {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(defs, service+".yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var s writtenDefinition
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&s); err != nil {
		t.Fatal(err)
	}
	return &s
}

// redefine gives src's service the definition text.
func redefine(t *testing.T, src, text string) {
	t.Helper()
	m, err := bundle.Read(src)
	if err != nil {
		t.Fatal(err)
	}
	defs := t.TempDir()
	writeGoldenInput(t, filepath.Join(defs, m.Service+".yaml"), []byte(text), 0o600)
	defined(t, src, defs)
}

// A program given with --bin goes beside the shipped files, whatever source
// the definition names, and must not replace one.
func TestBuild_GivenBinaryDoesNotReplaceAShippedFile(t *testing.T) {
	defs, bin := t.TempDir(), filepath.Join(t.TempDir(), "given")
	writeGoldenInput(t, bin, []byte("#!/bin/sh\n"), 0o755)
	writeGoldenInput(t, filepath.Join(defs, "example-client.yaml"), []byte("binary: {name: app, path: /opt/example/app}\ncommand: ['{bin}/app']\n"), 0o600)
	if err := os.Mkdir(filepath.Join(defs, "example-client"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeGoldenInput(t, filepath.Join(defs, "example-client", "app"), []byte("shipped"), 0o600)
	src := installedIn(t, defined(t, writeExport(t), defs), "/srv/rhumb")
	err := Build(src, filepath.Join(t.TempDir(), "bundle"), Options{Platform: "linux/amd64", Binary: bin})
	if err == nil || !strings.Contains(err.Error(), `shipped file "app" conflicts with the built executable`) {
		t.Errorf("got %v", err)
	}
}
