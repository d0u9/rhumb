package main

import (
	"bytes"
	"flag"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/d0u9/rhumb/internal/golden"
)

var updateUsage = flag.Bool("update", false, "write command usage baselines")

func TestUsageGolden(t *testing.T) {
	t.Setenv("RHUMB_ROOT", "")
	t.Setenv("RHUMB_SECRETS", "")
	cases := []struct {
		name string
		args []string
	}{
		{"no-args", nil}, {"help", []string{"--help"}}, {"unknown", []string{"example-unknown"}},
		{"check", []string{"check", "--help"}}, {"targets", []string{"targets", "--help"}},
		{"nodes", []string{"nodes", "--help"}},
		{"export", []string{"export", "--help"}}, {"secret", []string{"secret", "--help"}},
		{"init", []string{"init", "--help"}}, {"dns", []string{"dns", "--help"}},
		{"reservations", []string{"reservations", "--help"}}, {"migrate", []string{"migrate", "--help"}},
		{"deploy", []string{"deploy"}}, {"deploy-build", []string{"deploy", "build", "--help"}},
		{"deploy-gc", []string{"deploy", "gc", "--help"}},
		{"secret-sync", []string{"secret", "sync", "--help"}}, {"migrate-node", []string{"migrate", "node", "--help"}},
	}
	expected := map[string][]byte{}
	for _, tc := range cases {
		var stdout, stderr bytes.Buffer
		err := run(tc.args, nil, &stdout, &stderr)
		if err != nil {
			fmt.Fprintln(&stderr, "rhumb:", err)
		}
		if stdout.Len() != 0 {
			t.Fatalf("%s wrote unexpected stdout: %q", tc.name, stdout.String())
		}
		expected[tc.name+".golden"] = stderr.Bytes()
	}
	golden.CheckDir(t, filepath.Join("testdata", "usage"), expected, *updateUsage)
}
