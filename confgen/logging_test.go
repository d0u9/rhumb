package confgen

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestDeployLogging(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{"{}", "driver"},
		{"{driver: json-file, other: true}", "unknown key"},
		{"{driver: json-file, options: {example: [a]}}", "scalar"},
		{"{driver: json-file, options: {example: }}", "non-null scalar"},
		{"null", "mapping"},
		{"{driver: example, options: {example: 3}}", ""},
	} {
		var deploy map[string]any
		if err := yaml.Unmarshal([]byte("logging: "+tc.body), &deploy); err != nil {
			t.Fatal(err)
		}
		for where, err := range map[string]error{
			"deploy":   CheckDeploy("deploy", deploy),
			"defaults": func() error { _, err := loadContainer(t, "", "defaults: {logging: "+tc.body+"}"); return err }(),
		} {
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Errorf("%s %s: got %v, want %q", where, tc.body, err, tc.want)
			}
		}
	}
}
