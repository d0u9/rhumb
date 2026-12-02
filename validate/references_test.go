package validate

import (
	"testing"

	"github.com/d0u9/rhumb/resolve"
)

// Every reference kind's target is resolved in exactly one place: by
// validate's table, or by the stage resolvedElsewhere names.
func TestEveryTargetKindHasOneResolver(t *testing.T) {
	for _, k := range resolve.ReferenceKinds() {
		_, here := targetResolvers[k.Target]
		_, there := resolvedElsewhere[k.Target]
		if here == there {
			t.Errorf("%s: target %q is resolved by validate %v and elsewhere %v; want exactly one", k.Field, k.Target, here, there)
		}
	}
}
