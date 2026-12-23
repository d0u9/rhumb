package engine

import (
	"reflect"
	"testing"

	"github.com/d0u9/rhumb/bundle"
	"github.com/d0u9/rhumb/internal/limits"
)

func TestManifestLimits(t *testing.T) {
	r, _ := identityRenderer(t, "../derive/testdata/caller-identity")
	const id = "host-b/gate-01"
	inst := r.programByID(id)
	manifest := r.Data.Manifests[inst.Service]
	service := &limits.Limits{Memory: &limits.Limit{Max: 1 << 30, Written: "1g"}, PIDs: &limits.Limit{Max: 512, Written: "512"}}
	own := &limits.Limits{PIDs: &limits.Limit{Written: limits.Unlimited}}
	for _, tc := range []struct {
		name               string
		service, own, want *limits.Limits
	}{
		{"none", nil, nil, nil},
		{"service", service, nil, service},
		{"instance", nil, own, own},
		{"both", service, own, &limits.Limits{Memory: &limits.Limit{Max: 1 << 30, Written: "1g"}, PIDs: &limits.Limit{Written: limits.Unlimited}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest.Limits, inst.Limits = tc.service, tc.own
			r.Data.Manifests[inst.Service] = manifest
			data, err := r.manifestFor(id, targetRef{Node: "host-b", Service: inst.Service}, nil)
			if err != nil {
				t.Fatal(err)
			}
			got, err := bundle.Parse(data)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Limits, tc.want) {
				t.Errorf("limits = %+v, want %+v", got.Limits, tc.want)
			}
		})
	}
}
