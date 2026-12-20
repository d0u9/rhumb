package cli

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	yaml "gopkg.in/yaml.v3"

	"github.com/d0u9/rhumb/internal/testfixture"
)

// exportCLIRoot is the exportable root plus a selector that matches every
// target in it.
func exportCLIRoot(t *testing.T) (root, secretsDir string) {
	t.Helper()
	return testfixture.BuildExportableRoot(t)
}

// A second export into the same directory asks, instead of failing, and
// writing again replaces what is there.
func TestExport_AsksBeforeOverwritingAFolder(t *testing.T) {
	root, secretsDir := exportCLIRoot(t)
	dest := t.TempDir()
	args := []string{"*"}

	var out bytes.Buffer
	if err := Call(strings.NewReader(""), &out, io.Discard, append([]string{"export"}, args...), Values{"to": {dest}, "yes": {"true"}}, Settings{Root: root, Secrets: secretsDir}); err != nil {
		t.Fatalf("first export: %v", err)
	}
	written := filesUnder(t, dest)
	if len(written) == 0 {
		t.Fatal("first export wrote nothing")
	}

	// Answering no leaves the files exactly as they were.
	for _, path := range written {
		if err := os.WriteFile(path, []byte("stale"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out.Reset()
	if err := Call(strings.NewReader("n\n"), &out, io.Discard, append([]string{"export"}, args...), Values{"to": {dest}}, Settings{Root: root, Secrets: secretsDir}); err != nil {
		t.Fatalf("declined export: %v", err)
	}
	if got := out.String(); !strings.Contains(got, "(overwrites)") || !strings.Contains(got, "Overwrite") {
		t.Fatalf("report = %q, want it to name the existing files and ask", got)
	}
	if data, _ := os.ReadFile(written[0]); string(data) != "stale" {
		t.Fatalf("%s = %q, want it untouched after no", written[0], data)
	}

	// Answering yes replaces them.
	out.Reset()
	if err := Call(strings.NewReader("y\n"), &out, io.Discard, append([]string{"export"}, args...), Values{"to": {dest}}, Settings{Root: root, Secrets: secretsDir}); err != nil {
		t.Fatalf("accepted export: %v", err)
	}
	if data, _ := os.ReadFile(written[0]); string(data) == "stale" {
		t.Fatalf("%s was not replaced after yes", written[0])
	}
}

// A script that says --yes and not --overwrite is told what is in the way
// rather than replacing it.
func TestExport_YesAloneDoesNotOverwrite(t *testing.T) {
	root, secretsDir := exportCLIRoot(t)
	dest := t.TempDir()
	args := []string{"*"}
	flags := Values{"to": {dest}, "yes": {"true"}}

	var out bytes.Buffer
	if err := Call(strings.NewReader(""), &out, io.Discard, append([]string{"export"}, args...), flags, Settings{Root: root, Secrets: secretsDir}); err != nil {
		t.Fatalf("first export: %v", err)
	}
	out.Reset()
	err := Call(strings.NewReader(""), &out, io.Discard, append([]string{"export"}, args...), flags, Settings{Root: root, Secrets: secretsDir})
	if err == nil || !strings.Contains(err.Error(), "--overwrite") {
		t.Fatalf("second export error = %v, want it to name --overwrite", err)
	}

	out.Reset()
	flags["overwrite"] = []string{"true"}
	if err := Call(strings.NewReader(""), &out, io.Discard, append([]string{"export"}, args...), flags, Settings{Root: root, Secrets: secretsDir}); err != nil {
		t.Fatalf("export --overwrite: %v", err)
	}
}

// A .zip destination is the same question about one file.
func TestExport_AsksBeforeOverwritingAZip(t *testing.T) {
	root, secretsDir := exportCLIRoot(t)
	zipPath := filepath.Join(t.TempDir(), "bundle.zip")
	args := []string{"*"}

	var out bytes.Buffer
	if err := Call(strings.NewReader(""), &out, io.Discard, append([]string{"export"}, args...), Values{"zip": {zipPath}, "yes": {"true"}}, Settings{Root: root, Secrets: secretsDir}); err != nil {
		t.Fatalf("first export: %v", err)
	}
	out.Reset()
	if err := Call(strings.NewReader("y\n"), &out, io.Discard, append([]string{"export"}, args...), Values{"zip": {zipPath}}, Settings{Root: root, Secrets: secretsDir}); err != nil {
		t.Fatalf("second export: %v", err)
	}
	if got := out.String(); !strings.Contains(got, "already there") {
		t.Fatalf("report = %q, want it to say the archive is already there", got)
	}
}

func filesUnder(t *testing.T, dir string) []string {
	t.Helper()
	var paths []string
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() {
			paths = append(paths, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return paths
}

// --to - writes the rendered bytes and nothing else, so what a pipe reads is
// the file, not a report about it.
func TestExport_ToStdoutWritesOneFileAndNothingElse(t *testing.T) {
	root, secretsDir := exportCLIRoot(t)
	var plan bytes.Buffer

	var out bytes.Buffer
	err := Call(strings.NewReader(""), &out, &plan, []string{"export", "export:link", "user:friend-a"},
		Values{"to": {"-"}}, Settings{Root: root, Secrets: secretsDir})
	if err != nil {
		t.Fatalf("export to stdout: %v", err)
	}
	if !strings.HasPrefix(out.String(), "hysteria2://") {
		t.Fatalf("stdout = %q, want the rendered share link and nothing before it", out.String())
	}
	if strings.Contains(out.String(), "plaintext") {
		t.Fatalf("stdout = %q, want the warning on the other stream", out.String())
	}
	if !strings.Contains(plan.String(), "plaintext") {
		t.Fatalf("plan = %q, want the plaintext warning", plan.String())
	}
}

// Two files cannot both be stdout. The error names what matched, since
// narrowing the selector is what the caller does next.
func TestExport_ToStdoutRefusesSeveralFiles(t *testing.T) {
	root, secretsDir := exportCLIRoot(t)

	var out bytes.Buffer
	err := Call(strings.NewReader(""), &out, io.Discard, []string{"export", "*"},
		Values{"to": {"-"}}, Settings{Root: root, Secrets: secretsDir})
	if err == nil {
		t.Fatal("export of several files to stdout: want an error")
	}
	if !strings.Contains(err.Error(), "--format yaml") || !strings.Contains(err.Error(), "share.txt") {
		t.Fatalf("error = %v, want it to name what matched and the way to write them all", err)
	}
	if out.Len() != 0 {
		t.Fatalf("stdout = %q, want nothing written", out.String())
	}
}

// --format yaml carries every file on one stream, each keeping the path it
// would have had in a bundle.
func TestExport_ToStdoutYAMLCarriesEveryFileWithItsPath(t *testing.T) {
	root, secretsDir := exportCLIRoot(t)

	var out, plan bytes.Buffer
	err := Call(strings.NewReader(""), &out, &plan, []string{"export", "*"},
		Values{"to": {"-"}, "format": {"yaml"}}, Settings{Root: root, Secrets: secretsDir})
	if err != nil {
		t.Fatalf("export as yaml: %v", err)
	}

	if !strings.Contains(plan.String(), "plaintext") {
		t.Fatal("missing plaintext warning")
	}
	var doc Envelope
	if err := yaml.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("stdout is not yaml: %v\n%s", err, out.String())
	}
	if len(doc.Files) < 2 {
		t.Fatalf("files = %d, want every rendered file", len(doc.Files))
	}
	for _, f := range doc.Files {
		if f.Path == "" || f.Content == "" {
			t.Fatalf("entry = %+v, want a path and its content", f)
		}
	}
}

// --overwrite answers a question stdout never asks, and --format answers one
// a directory never asks. Either one against the wrong destination is a
// mistake worth naming rather than ignoring.
func TestExport_StdoutFlagsRefuseTheWrongDestination(t *testing.T) {
	root, secretsDir := exportCLIRoot(t)

	cases := []struct {
		name  string
		flags Values
		want  string
	}{
		{"overwrite to stdout", Values{"to": {"-"}, "overwrite": {"true"}}, "--overwrite"},
		{"unknown format", Values{"to": {"-"}, "format": {"json"}}, "unknown --format"},
		{"format to a directory", Values{"to": {t.TempDir()}, "format": {"yaml"}}, "--to -"},
		{"stdout and zip", Values{"to": {"-"}, "zip": {filepath.Join(t.TempDir(), "b.zip")}}, "two destinations"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var out bytes.Buffer
			err := Call(strings.NewReader(""), &out, io.Discard, []string{"export", "*"}, c.flags, Settings{Root: root, Secrets: secretsDir})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error = %v, want one naming %q", err, c.want)
			}
			if out.Len() != 0 {
				t.Fatalf("stdout = %q, want nothing written", out.String())
			}
		})
	}
}

func TestOverwriteStillConfirmsWithoutYes(t *testing.T) {
	root, secrets := exportCLIRoot(t)
	dest := t.TempDir()
	var out bytes.Buffer
	err := Call(strings.NewReader("n\n"), &out, io.Discard, []string{"export", "*"}, Values{"to": {dest}, "overwrite": {"true"}}, Settings{Root: root, Secrets: secrets})
	if err != nil || !strings.Contains(out.String(), "Write them?") || len(filesUnder(t, dest)) != 0 {
		t.Fatal(err, out.String())
	}
}

func TestExportWarningFailurePreventsPlaintextOutput(t *testing.T) {
	root, secrets := exportCLIRoot(t)
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"single", []string{"export", "export:link", "user:friend-a", "--to", "-"}},
		{"yaml", []string{"export", "*", "--to", "-", "--format", "yaml"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader, writer := io.Pipe()
			if err := reader.Close(); err != nil {
				t.Fatal(err)
			}
			defer writer.Close()
			var output bytes.Buffer
			err := Execute(tc.args, strings.NewReader(""), &output, writer, Settings{Root: root, Secrets: secrets})
			if !errors.Is(err, io.ErrClosedPipe) || output.Len() != 0 {
				t.Fatalf("warning failure = %v, stdout length = %d", err, output.Len())
			}
		})
	}
}
