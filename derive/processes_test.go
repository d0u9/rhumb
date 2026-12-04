package derive

import (
	"slices"
	"testing"
)

func TestServiceProgramsAndRoutesThrough(t *testing.T) {
	model := accessFixture(t)
	var ids []string
	for node, program := range model.ServicePrograms("example-server") {
		if node.ID != "host-a" {
			t.Fatalf("program node = %q", node.ID)
		}
		ids = append(ids, program.ID)
	}
	if !slices.Equal(ids, []string{"host-a/example-server"}) {
		t.Fatalf("programs = %v", ids)
	}
	got := model.g.RoutesUsingAny(map[string]bool{"host-a/example-client": true, "host-a/example-server": true})
	want := []string{"example-chain", "example-first", "example-second"}
	if !slices.Equal(got, want) {
		t.Fatalf("routes = %v, want %v", got, want)
	}
}
