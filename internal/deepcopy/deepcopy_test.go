package deepcopy

import (
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

func TestDeepcopyHasNoRhumbDependencies(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v: %s", err, out)
	}
	for dep := range strings.FieldsSeq(string(out)) {
		if strings.HasPrefix(dep, "github.com/d0u9/rhumb/") && dep != "github.com/d0u9/rhumb/internal/deepcopy" {
			t.Errorf("deepcopy imports %s", dep)
		}
	}
}

func TestOf(t *testing.T) {
	type inner struct{ Names []string }
	type outer struct {
		Pointer    *inner
		Slice      []inner
		Map        map[string][]string
		Any        any
		NilSlice   []string
		EmptySlice []string
		NilMap     map[string]string
		private    int
	}
	sample := func() outer {
		return outer{Pointer: &inner{[]string{"a"}}, Slice: []inner{{[]string{"a"}}}, Map: map[string][]string{"k": {"a"}}, Any: []string{"a"}, EmptySlice: []string{}, private: 1}
	}
	v := sample()
	c := Of(v)
	if !reflect.DeepEqual(c, v) {
		t.Fatalf("copied %+v, want %+v", c, v)
	}
	c.Pointer.Names[0], c.Slice[0].Names[0], c.Map["k"][0], c.Any.([]string)[0] = "b", "b", "b", "b"
	if want := sample(); !reflect.DeepEqual(v, want) {
		t.Errorf("a change to the copy reached the original: %+v", v)
	}
	if p := Of(&v); p == &v || !reflect.DeepEqual(*p, v) {
		t.Errorf("a copied pointer: %+v", p)
	}
}
