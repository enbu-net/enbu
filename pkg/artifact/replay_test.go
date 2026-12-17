package artifact

import (
	"errors"
	"slices"
	"testing"
)

func TestReplayKeepsIndependentHistoryAndPendingParents(t *testing.T) {
	t.Parallel()
	for _, pinned := range []bool{false, true} {
		var r Register
		base := changes(edit(1, nil))
		if pinned {
			if err := r.ApplyVerified(Digest{1}, base); err != nil {
				t.Fatal(err)
			}
		}
		queue := map[Digest]*Changes{
			{1}: base,
			{2}: changes(edit(1, nil, 1)),
			{3}: changes(edit(1, nil, 1)),
			{4}: changes(edit(2, nil, 1)), // Commit 1 edits only Artifact 1.
			{5}: changes(edit(2, nil, 4), edit(3, nil, 9)),
			{6}: changes(edit(3, nil, 9)), // 9 may arrive on the next listing.
			{7}: nil,
			{8}: changes(edit(4, nil, 7)),
		}
		if err := r.Replay(queue); err != nil {
			t.Fatal(err)
		}
		want := []Version{{Commit: Digest{2}, Artifact: ID{1}}, {Commit: Digest{3}, Artifact: ID{1}}}
		if !slices.Equal(r.Heads(ID{1}), want) || len(r.applied) != 3 {
			t.Fatal("concurrent history not preserved", r.Receipts())
		}
		for _, id := range []Digest{{4}, {5}, {7}, {8}} {
			if _, exists := queue[id]; exists {
				t.Fatalf("rejected change still pending: %v", id)
			}
		}
		if queue[Digest{6}] == nil {
			t.Fatal("lost pending change")
		}
		queue[Digest{9}] = changes(edit(3, nil))
		if err := r.Replay(queue); err != nil || !r.Applied(Digest{6}) || len(r.applied) != 5 {
			t.Fatal("retry did not preserve all valid history", err)
		}
	}
}

func TestReplayReceiptsStillRequiresEveryCommit(t *testing.T) {
	t.Parallel()
	base := Version{Commit: Digest{1}, Artifact: ID{1}}
	next := Version{Commit: Digest{2}, Artifact: ID{2}}
	_, err := ReplayReceipts([]Receipt{
		{Version: base, Observed: []Version{}},
		{Version: next, Observed: []Version{{Commit: base.Commit, Artifact: next.Artifact}}},
	})
	if !errors.Is(err, ErrInvalid) {
		t.Fatal("accepted a partial baseline", err)
	}
}
