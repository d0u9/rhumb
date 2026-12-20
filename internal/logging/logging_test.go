package logging

import (
	"reflect"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestLoggingYAMLAndDeployValuesAgree(t *testing.T) {
	const body = `
driver: &driver example
options: &options {count: 0x10, float: 1.0, flag: true, literal: "0x10"}
logging: {driver: *driver, options: *options}
`
	var typed struct{ Logging *Logging }
	if err := yaml.Unmarshal([]byte(body), &typed); err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := yaml.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatal(err)
	}
	parsed, err := Parse(raw["logging"])
	if err != nil {
		t.Fatal(err)
	}
	want := &Logging{Driver: "example", Options: map[string]string{
		"count": "16", "float": "1", "flag": "true", "literal": "0x10",
	}}
	if !reflect.DeepEqual(typed.Logging, want) || !reflect.DeepEqual(parsed, want) {
		t.Fatalf("typed = %+v, deploy = %+v, want %+v", typed.Logging, parsed, want)
	}
}
