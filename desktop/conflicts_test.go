package desktop

import (
	"context"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

// conflictFixture has alice and bob change KEY at the same time: bob publishes
// while alice is publishing, so both revisions survive and KEY conflicts.
func conflictFixture(t *testing.T) *membersFixture {
	t.Helper()
	f := newMembersFixture(t)
	if err := f.alice.ApproveMember(f.bobDevice, ""); err != nil {
		t.Fatal(err)
	}
	if err := addShown(t, f.alice, "", "KEY", "base"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.bob.ListVariables("", ""); err != nil {
		t.Fatal(err)
	}
	raced := false
	f.alice.app.Storage = storagetest.Wrap(f.store, storagetest.Hooks{
		Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
			if o.Kind == storage.KindState && !raced {
				raced = true
				if err := editShown(t, f.bob, "", "KEY", "bob's"); err != nil {
					t.Error(err)
				}
			}
			return next.Publish(ctx, o)
		},
	})
	if err := editShown(t, f.alice, "", "KEY", "alice's"); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestConflictsCanBeListedAndResolvedFromTheDesktop(t *testing.T) {
	t.Parallel()
	f := conflictFixture(t)
	if _, err := f.alice.ListVariables("", ""); !apperr.Is(err, apperr.CodeEditConflict) {
		t.Fatalf("list on a conflict: %v", err)
	}
	set, err := f.alice.ListConflicts("")
	if err != nil || set.Environment != "default" || len(set.Heads) != 2 || len(set.Conflicts) != 1 || set.Conflicts[0].Key != "KEY" {
		t.Fatalf("conflicts: %+v %v", set, err)
	}
	values := map[string]bool{}
	for _, c := range set.Conflicts[0].Candidates {
		values[c.Value] = true
	}
	if !values["alice's"] || !values["bob's"] {
		t.Fatalf("candidates: %+v", set.Conflicts[0].Candidates)
	}
	if err := f.alice.ResolveConflicts("", set.Heads, []app.ConflictChoice{{Key: "KEY", Value: "bob's"}}); err != nil {
		t.Fatal(err)
	}
	for _, who := range []*Service{f.alice, f.bob} {
		got, err := who.ListVariables("", "")
		if err != nil || len(got.Files[0].Variables) != 1 || got.Files[0].Variables[0].Value != "bob's" {
			t.Fatalf("after resolving: %+v %v", got, err)
		}
	}
	if set, err := f.bob.ListConflicts(""); err != nil || len(set.Conflicts) != 0 {
		t.Fatalf("conflicts after resolving: %+v %v", set, err)
	}
}

func TestResolvingAConflictCanDeleteTheKey(t *testing.T) {
	t.Parallel()
	f := conflictFixture(t)
	set, err := f.bob.ListConflicts("")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.bob.ResolveConflicts("", set.Heads, []app.ConflictChoice{{Key: "KEY", Delete: true}}); err != nil {
		t.Fatal(err)
	}
	if got, err := f.alice.ListVariables("", ""); err != nil || len(got.Files[0].Variables) != 0 {
		t.Fatalf("after deleting: %+v %v", got, err)
	}
}

func TestResolvingRefusesStaleHeadsAndDuplicateKeys(t *testing.T) {
	t.Parallel()
	f := conflictFixture(t)
	set, err := f.alice.ListConflicts("")
	if err != nil {
		t.Fatal(err)
	}
	err = f.alice.ResolveConflicts("", set.Heads, []app.ConflictChoice{{Key: "KEY", Value: "a"}, {Key: "KEY", Value: "b"}})
	if !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("duplicate key: %v", err)
	}
	// A choice made from heads that are no longer the current ones publishes nothing.
	err = f.alice.ResolveConflicts("", set.Heads[:1], []app.ConflictChoice{{Key: "KEY", Value: "a"}})
	if !apperr.Is(err, apperr.CodeConflict) {
		t.Fatalf("stale heads: %v", err)
	}
	// Leaving a conflicted key undecided publishes nothing either.
	err = f.alice.ResolveConflicts("", set.Heads, nil)
	if !apperr.Is(err, apperr.CodeEditConflict) {
		t.Fatalf("nothing decided: %v", err)
	}
	if _, err := f.alice.ListVariables("", ""); !apperr.Is(err, apperr.CodeEditConflict) {
		t.Fatalf("still conflicted: %v", err)
	}
}
