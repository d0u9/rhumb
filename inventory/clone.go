package inventory

import "github.com/d0u9/rhumb/internal/deepcopy"

// Clone is one deep copy of the root: no slice, map or pointer of the
// result is shared with r, so a stage that needs a modified inventory edits
// the copy and leaves what Load returned as it was.
func (r *Root) Clone() *Root { return deepcopy.Of(r) }
