package artifact

import (
	"errors"
	"slices"
	"testing"
)

func TestAcceptedReceiptIndexIncludesParentlessVersions(t *testing.T) {
	t.Parallel()
	var r Register
	first := Version{Commit: Digest{1}, Artifact: ID{1}}
	second := Version{Commit: Digest{2}, Artifact: ID{1}}
	foreign := Version{Commit: first.Commit, Artifact: ID{2}}
	if r.Known(first) || r.ReceiptCount() != 0 {
		t.Fatal("empty register knows a version")
	}
	if err := r.ApplyVerified(first.Commit, changes(edit(1, nil))); err != nil {
		t.Fatal(err)
	}
	if !r.Known(first) || len(r.Observed(first)) != 0 || r.Known(foreign) || r.ReceiptCount() != 1 {
		t.Fatal("parentless receipt was not indexed exactly once")
	}
	if err := r.ApplyVerified(second.Commit, changes(edit(2, nil, 1))); !errors.Is(err, ErrDependency) {
		t.Fatalf("foreign receipt accepted: %v", err)
	}
	if err := r.ApplyVerified(second.Commit, changes(edit(1, nil, 1))); err != nil {
		t.Fatal(err)
	}
	restored, err := ReplayReceipts(r.Receipts())
	if err != nil {
		t.Fatal(err)
	}
	if !restored.Known(first) || !restored.Known(second) || restored.Known(foreign) ||
		restored.ReceiptCount() != 2 || !slices.Equal(r.Proofs(), restored.Proofs()) {
		t.Fatal("restored index differs")
	}
	versions, err := restored.Versions(first.Artifact)
	if err != nil || !slices.Equal(versions, []Version{second, first}) {
		t.Fatal(versions, err)
	}
}
