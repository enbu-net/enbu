package artifact

import (
	"slices"
	"testing"
)

func TestVersionsOrdersCausalHistoryAndConcurrentSiblings(t *testing.T) {
	t.Parallel()
	item := ID{1}
	old := Version{Artifact: item, Commit: Digest{0x90}}
	left := Version{Artifact: item, Commit: Digest{0x40}}
	right := Version{Artifact: item, Commit: Digest{0x70}}
	merge := Version{Artifact: item, Commit: Digest{0x10}}
	other := Version{Artifact: ID{2}, Commit: Digest{1}}
	r := Register{
		known:    map[Version]bool{left: true, old: true, merge: true, right: true, other: true},
		observed: map[Version][]Version{left: {old}, right: {old}, merge: {left, right}},
	}
	got, err := r.Versions(item)
	if err != nil || !slices.Equal(got, []Version{merge, right, left, old}) {
		t.Fatal(got, err)
	}
	if empty, err := r.Versions(ID{3}); err != nil || len(empty) != 0 {
		t.Fatal(empty, err)
	}
}
