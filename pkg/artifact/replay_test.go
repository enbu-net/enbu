package artifact

import (
	"errors"
	"maps"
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

// A Commit that would take the register past its limit is dropped with its
// descendants, not left pending, and the rest of the batch still applies.
func TestReplayWithinDropsCommitsPastTheLimit(t *testing.T) {
	t.Parallel()
	var r Register
	queue := map[Digest]*Changes{
		{1}: changes(edit(1, nil), edit(2, nil)), // two receipts: over a limit of 1
		{2}: changes(edit(3, nil)),
		{3}: changes(edit(1, nil, 1)), // fits, but builds on the dropped Commit 1
	}
	if err := r.ReplayWithin(queue, 1, nil); err != nil {
		t.Fatal(err)
	}
	if !r.Applied(Digest{2}) || r.Applied(Digest{1}) || r.Applied(Digest{3}) || r.ReceiptCount() != 1 {
		t.Fatal("limit not kept", r.Receipts())
	}
	for _, id := range []Digest{{1}, {3}} {
		if _, pending := queue[id]; pending {
			t.Fatalf("dropped Commit left pending: %v", id)
		}
	}
}

// Independent Commits that compete for the last slot are kept by digest
// within one batch; a Commit applied in an earlier batch stays.
func TestReplayWithinTieBreakAndEarlierBatches(t *testing.T) {
	t.Parallel()
	batch := func() map[Digest]*Changes {
		return map[Digest]*Changes{{1}: changes(edit(1, nil)), {2}: changes(edit(2, nil))}
	}
	var once Register
	if err := once.ReplayWithin(batch(), 1, nil); err != nil {
		t.Fatal(err)
	}
	if !once.Applied(Digest{1}) || once.Applied(Digest{2}) {
		t.Fatal("tie not broken by digest", once.Receipts())
	}
	var split Register
	if err := split.ReplayWithin(map[Digest]*Changes{{2}: changes(edit(2, nil))}, 1, nil); err != nil {
		t.Fatal(err)
	}
	if err := split.ReplayWithin(batch(), 1, nil); err != nil {
		t.Fatal(err)
	}
	if !split.Applied(Digest{2}) || split.Applied(Digest{1}) || split.ReceiptCount() != 1 {
		t.Fatal("earlier batch not kept within the limit", split.Receipts())
	}
}

// A Commit this device accepted before is applied first and never dropped,
// and a dropped Commit takes along descendants still waiting on another
// parent, so none of them is left pending.
func TestReplayWithinKeepsAcceptedAndSweepsPending(t *testing.T) {
	t.Parallel()
	var r Register
	queue := map[Digest]*Changes{
		{1}: changes(edit(1, nil)),
		{2}: changes(edit(2, nil)),
	}
	if err := r.ReplayWithin(queue, 1, map[Digest]bool{{2}: true}); err != nil {
		t.Fatal(err)
	}
	if !r.Applied(Digest{2}) || r.Applied(Digest{1}) {
		t.Fatal("accepted Commit not kept", r.Receipts())
	}
	var s Register
	queue = map[Digest]*Changes{
		{1}: changes(edit(1, nil), edit(2, nil)), // over a limit of 1
		{3}: changes(edit(1, nil, 1), edit(3, nil, 9)),
	}
	if err := s.ReplayWithin(queue, 1, nil); err != nil {
		t.Fatal(err)
	}
	if len(queue) != 0 {
		t.Fatalf("left pending: %v", slices.Collect(maps.Keys(queue)))
	}
}
