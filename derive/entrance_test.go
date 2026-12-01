package derive_test

import (
	"slices"
	"testing"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

func TestEntrances(t *testing.T) {
	const id = "host-b/gate-01"
	const proxy = "host-b/proxy-01"
	tests := []struct {
		name      string
		configure func(*inventory.Root, map[string]confgen.Manifest)
		hop       resolve.Hop
	}{
		{"direct", func(inv *inventory.Root, _ map[string]confgen.Manifest) {
			delete(inv.Routes, "push")
		}, resolve.Hop{Instance: id, Port: "web"}},
		{"dispatch by name", func(_ *inventory.Root, manifests map[string]confgen.Manifest) {
			m := manifests["example-proxy"]
			m.Identity = confgen.IdentityOwn
			manifests["example-proxy"] = m
		}, resolve.Hop{Instance: proxy, Port: "https"}},
		{"caller proxy", func(*inventory.Root, map[string]confgen.Manifest) {}, resolve.Hop{Instance: proxy, Port: "https"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			l, err := engine.Load("testdata/caller-identity")
			if err != nil {
				t.Fatal(err)
			}
			inv := l.Inv.Clone()
			tc.configure(inv, l.Manifests)
			m, err := derive.Derive(resolve.Resolve(inv), l.Manifests)
			if err != nil {
				t.Fatal(err)
			}
			want := []derive.Entrance{{Hop: tc.hop, Name: "push.example.com", Node: "host-b"}}
			if got := m.Entrances(id, "web"); !slices.Equal(got, want) {
				t.Fatalf("Entrances = %+v, want %+v", got, want)
			}
		})
	}
}
