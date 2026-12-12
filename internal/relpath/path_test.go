package relpath

import (
	"slices"
	"testing"
)

func TestFoldMatchesCaseInsensitiveFilesystems(t *testing.T) {
	// U+212A KELVIN SIGN folds with k and K.
	if Fold("a/K") != Fold("A/k") || Fold("K") != Fold("k") {
		t.Fatal("case variants fold differently")
	}
}

func TestCollisionsListEveryKind(t *testing.T) {
	paths := []string{"a/b", "a/b", "A/B", "c", "c/d"}
	var got []CollisionKind
	for _, c := range Collisions(paths) {
		got = append(got, c.Kind)
	}
	if want := []CollisionKind{Same, Case, Blocks}; !slices.Equal(got, want) {
		t.Fatalf("kinds = %v, want %v", got, want)
	}
}

func TestParentsNearestFirst(t *testing.T) {
	if got := slices.Collect(Parents("a/b/c")); !slices.Equal(got, []string{"a/b", "a"}) {
		t.Fatalf("Parents = %v", got)
	}
}
