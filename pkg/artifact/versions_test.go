package artifact

import (
	"errors"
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

func TestVersionsRetainsCheckpointTombstoneParents(t *testing.T) {
	t.Parallel()
	item := ID{1}
	first := Version{Artifact: item, Commit: Digest{1}}
	tombstone := Version{Artifact: item, Commit: Digest{2}}
	restored := Version{Artifact: item, Commit: Digest{3}}
	var active Register
	if err := active.ApplyVerified(first.Commit, changes(edit(1, inline([]byte("old"))))); err != nil {
		t.Fatal(err)
	}
	if err := active.ApplyVerified(tombstone.Commit, changes(edit(1, nil, 1))); err != nil {
		t.Fatal(err)
	}
	var r Register
	if err := r.RestoreBaseline(active.Receipts(), []Candidate{{Version: tombstone}}); err != nil {
		t.Fatal(err)
	}
	if err := r.ApplyVerified(restored.Commit, changes(edit(1, inline([]byte("new")), 2))); err != nil {
		t.Fatal(err)
	}
	versions, err := r.Versions(item)
	if err != nil || !slices.Equal(versions, []Version{restored, tombstone, first}) {
		t.Fatal(versions, err)
	}
}

func TestVersionsRejectsIncompleteAcceptedReceipts(t *testing.T) {
	t.Parallel()
	item := ID{1}
	parent := Version{Artifact: item, Commit: Digest{1}}
	child := Version{Artifact: item, Commit: Digest{2}}
	other := Version{Artifact: item, Commit: Digest{3}}
	r := Register{
		known:    map[Version]bool{child: true, other: true},
		observed: map[Version][]Version{child: {parent}},
	}
	if versions, err := r.Versions(item); !errors.Is(err, ErrDependency) || len(versions) != 0 {
		t.Fatal("accepted history must not use a partial order", versions, err)
	}
}
