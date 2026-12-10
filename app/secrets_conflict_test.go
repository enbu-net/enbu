package app

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/enbu-net/enbu/pkg/dotenv"
	"github.com/enbu-net/enbu/pkg/environment"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

// sharedWorkspace is a workspace with two members who see the same storage.
func sharedWorkspace(t *testing.T) (alice, bob *App) {
	t.Helper()
	alice = newAlice(t)
	bob = approved(t, alice)
	return alice, bob
}

func listOK(t *testing.T, a *App) map[string]string {
	t.Helper()
	got, err := a.ListVariables(bg, "default", "")
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// raceOnPublish makes other write while the first State publish of a is in
// flight: after a's last look at the storage, before its revision lands. This
// is the window where a lost update would happen.
func raceOnPublish(a *App, other func()) {
	done := false
	a.Storage = storagetest.Wrap(a.Storage, storagetest.Hooks{
		Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
			if o.Kind == storage.KindState && !done {
				done = true
				other()
			}
			return next.Publish(ctx, o)
		},
	})
}

// The point of the design: two successful concurrent writes both survive.
func TestConcurrentWritesOfDifferentKeysBothSurvive(t *testing.T) {
	t.Parallel()
	alice, bob := sharedWorkspace(t)
	raceOnPublish(alice, func() {
		if err := bob.AddVariable(bg, Env("default"), "", "FROM_BOB", "b"); err != nil {
			t.Error(err)
		}
	})
	if err := alice.AddVariable(bg, Env("default"), "", "FROM_ALICE", "a"); err != nil {
		t.Fatal(err)
	}
	for name, who := range map[string]*App{"alice": alice, "bob": bob} {
		got := listOK(t, who)
		if got["FROM_ALICE"] != "a" || got["FROM_BOB"] != "b" || got["KEY"] != "v1" {
			t.Fatalf("%s sees %v", name, got)
		}
	}
	// The next write merges the two heads into one revision.
	if err := alice.AddVariable(bg, Env("default"), "", "LATER", "x"); err != nil {
		t.Fatal(err)
	}
	s, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	read, err := s.readResource(bg, s.resource("default"), false)
	if err != nil || len(read.heads) != 1 || len(read.heads[0].Parents) != 2 {
		t.Fatalf("heads did not converge: %+v %v", read, err)
	}
}

// A head that appears while the user is editing is merged in the same revision.
func TestHeadThatAppearsWhileEditingIsMergedBeforePublishing(t *testing.T) {
	t.Parallel()
	alice, bob := sharedWorkspace(t)
	events := &recordingEvents{}
	alice.Events = events
	raced := false
	err := alice.changeEnvironment(bg, Env("default"), writeRequest{op: "add", change: func(secrets environment.Content) error {
		if !raced {
			raced = true
			if err := bob.AddVariable(bg, Env("default"), "", "FROM_BOB", "b"); err != nil {
				t.Error(err)
			}
		}
		return secrets.EditVariables(".env", func(doc *dotenv.Document) error { return doc.Set("FROM_ALICE", "a") })
	}})
	if err != nil {
		t.Fatal(err)
	}
	// Each attempt starts by reading: a second read is the one retry.
	reads := 0
	for _, step := range events.steps {
		if step.Step == StepFetch && step.Status == StepStart {
			reads++
		}
	}
	if reads != 2 {
		t.Fatalf("attempts = %d, want two: %v", reads, events.steps)
	}
	got := listOK(t, alice)
	if got["FROM_ALICE"] != "a" || got["FROM_BOB"] != "b" {
		t.Fatalf("secrets = %v", got)
	}
}

func TestConcurrentEditsOfOneKeyStopForAPersonToChoose(t *testing.T) {
	t.Parallel()
	alice, bob := sharedWorkspace(t)
	raceOnPublish(alice, func() {
		if err := bob.EditVariable(bg, Env("default"), "", "KEY", "bob's"); err != nil {
			t.Error(err)
		}
	})
	// Both writes succeed; nothing is lost and nothing is chosen silently.
	if err := alice.EditVariable(bg, Env("default"), "", "KEY", "alice's"); err != nil {
		t.Fatal(err)
	}
	for _, who := range []*App{alice, bob} {
		if _, err := who.ListVariables(bg, "default", ""); !apperr.Is(err, apperr.CodeEditConflict) {
			t.Fatalf("list on a conflict: %v", err)
		}
		if _, _, _, err := who.PullDotEnv(bg, "default"); !apperr.Is(err, apperr.CodeEditConflict) {
			t.Fatalf("pull on a conflict: %v", err)
		}
		if err := who.AddVariable(bg, Env("default"), "", "OTHER", "x"); !apperr.Is(err, apperr.CodeEditConflict) {
			t.Fatalf("write on a conflict: %v", err)
		}
	}
	set, err := bob.ListConflicts(bg, "default")
	if err != nil || len(set.Conflicts) != 1 || set.Conflicts[0].Key != "KEY" || len(set.Conflicts[0].Candidates) != 2 {
		t.Fatalf("conflicts = %+v %v", set, err)
	}
	conflicts := set.Conflicts
	values := map[string]bool{}
	for _, c := range conflicts[0].Candidates {
		values[c.Value] = true
	}
	if !values["alice's"] || !values["bob's"] {
		t.Fatalf("candidates lost a value: %+v", conflicts[0].Candidates)
	}

	// Settling every conflict publishes a merge revision.
	if err := bob.ResolveConflicts(bg, "default", set.Heads, []ConflictChoice{}); !apperr.Is(err, apperr.CodeEditConflict) {
		t.Fatalf("resolving nothing: %v", err)
	}
	twice := []ConflictChoice{{Key: "KEY", Value: "a"}, {Key: "KEY", Delete: true}}
	if err := bob.ResolveConflicts(bg, "default", set.Heads, twice); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("a key decided twice: %v", err)
	}
	if err := bob.ResolveConflicts(bg, "default", set.Heads, []ConflictChoice{{Key: "KEY", Value: "alice's"}}); err != nil {
		t.Fatal(err)
	}
	for _, who := range []*App{alice, bob} {
		if got := listOK(t, who); got["KEY"] != "alice's" {
			t.Fatalf("after resolving: %v", got)
		}
	}
}

func TestResolveCanDeleteAndLateWritesStillConflict(t *testing.T) {
	t.Parallel()
	alice, bob := sharedWorkspace(t)
	raceOnPublish(alice, func() {
		if err := bob.DeleteVariable(bg, Env("default"), "", "KEY"); err != nil {
			t.Error(err)
		}
	})
	if err := alice.EditVariable(bg, Env("default"), "", "KEY", "kept"); err != nil {
		t.Fatal(err)
	}
	set, err := alice.ListConflicts(bg, "default")
	if err != nil || len(set.Conflicts) != 1 {
		t.Fatalf("delete against edit: %+v %v", set, err)
	}
	deleted := false
	for _, c := range set.Conflicts[0].Candidates {
		deleted = deleted || c.Deleted
	}
	if !deleted {
		t.Fatal("the deletion is not offered as a candidate")
	}
	if err := alice.ResolveConflicts(bg, "default", set.Heads, []ConflictChoice{{Key: "KEY", Delete: true}}); err != nil {
		t.Fatal(err)
	}
	if got := listOK(t, bob); len(got) != 0 {
		t.Fatalf("after deleting: %v", got)
	}
}

// A listing that does not show a revision yet makes a fork, not a lost update.
func TestStaleListingMakesAForkNotALostUpdate(t *testing.T) {
	t.Parallel()
	alice, bob := sharedWorkspace(t)
	if err := bob.AddVariable(bg, Env("default"), "", "FROM_BOB", "b"); err != nil {
		t.Fatal(err)
	}
	// Alice's storage view does not list bob's revision yet.
	storeReal := alice.Storage
	bs, err := bob.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	sv, err := bs.loadResource(bg, bs.resource("default"))
	bs.Close()
	if err != nil || len(sv.Heads) != 1 {
		t.Fatalf("bob's view: %v", err)
	}
	newest := sv.Heads[0].Digest
	alice.Storage = hide(storeReal, newest)
	if err := alice.AddVariable(bg, Env("default"), "", "FROM_ALICE", "a"); err != nil {
		t.Fatal(err)
	}
	alice.Storage = storeReal
	for _, who := range []*App{alice, bob} {
		got := listOK(t, who)
		if got["FROM_ALICE"] != "a" || got["FROM_BOB"] != "b" {
			t.Fatalf("after the listing caught up: %v", got)
		}
	}
}

func TestSyncEnvironmentCancellation(t *testing.T) {
	t.Parallel()
	a := newTestApp(t, "owner", "repo", "default", mustKeyPair(t), map[string]string{"KEY": "value"})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := SyncEnvironment(ctx, a, "default"); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want cancellation", err)
	}
}

func TestSecretsChangingEveryAttemptEventuallyReportsAConflict(t *testing.T) {
	t.Parallel()
	alice, bob := sharedWorkspace(t)
	n := 0
	err := alice.changeEnvironment(bg, Env("default"), writeRequest{op: "add", change: func(secrets environment.Content) error {
		n++
		if err := bob.AddVariable(bg, Env("default"), "", "BUSY"+string(rune('a'+n)), "x"); err != nil {
			t.Error(err)
		}
		secrets["MINE"] = "1"
		return nil
	}})
	if !apperr.Is(err, apperr.CodeConflict) {
		t.Fatalf("a storage that changes on every attempt: %v", err)
	}
	if n != maxRetries {
		t.Fatalf("attempts = %d, want %d", n, maxRetries)
	}
}

var _ = digest.Digest("")

// A choice is made against the values the person saw. If another value shows up
// before they decide, it must not be swept away by a choice made without it.
func TestResolveRefusesWhenAValueAppearedAfterTheListing(t *testing.T) {
	t.Parallel()
	alice, bob := sharedWorkspace(t)
	raceOnPublish(alice, func() {
		if err := bob.EditVariable(bg, Env("default"), "", "KEY", "bob's"); err != nil {
			t.Error(err)
		}
	})
	if err := alice.EditVariable(bg, Env("default"), "", "KEY", "alice's"); err != nil {
		t.Fatal(err)
	}
	set, err := alice.ListConflicts(bg, "default")
	if err != nil || len(set.Conflicts) != 1 || set.ID == "" {
		t.Fatalf("listing: %+v %v", set, err)
	}

	// A third value for KEY arrives, written from the same base as the others.
	s, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	read, err := s.readResource(bg, s.resource("default"), false)
	if err != nil {
		t.Fatal(err)
	}
	third, err := encryptForTest(s, s.resource("default"), map[string]string{"KEY": "carol's"})
	if err != nil {
		t.Fatal(err)
	}
	baseRev := read.heads[0].Parents
	publishRevision(t, alice.Storage, bob, s.workspace, s.resource("default"), s.head.Digest, third, baseRev...)

	err = alice.ResolveConflicts(bg, "default", set.Heads, []ConflictChoice{{Key: "KEY", Value: "alice's"}})
	if !apperr.Is(err, apperr.CodeConflict) {
		t.Fatalf("resolving against a stale listing: %v", err)
	}
	fresh, err := alice.ListConflicts(bg, "default")
	if err != nil || fresh.ID == set.ID || len(fresh.Conflicts[0].Candidates) != 3 {
		t.Fatalf("the new value is not offered: %+v %v", fresh, err)
	}
	if err := alice.ResolveConflicts(bg, "default", fresh.Heads, []ConflictChoice{{Key: "KEY", Value: "alice's"}}); err != nil {
		t.Fatalf("resolving the listing that was shown: %v", err)
	}
}

// A read transfers only the ciphertexts whose content it uses: the heads, and
// the merge base when they must be merged. Building the DAG reads heads only,
// so the cost does not grow with the length of the history.
func TestReadingOpensOnlyTheCiphertextsItUses(t *testing.T) {
	t.Parallel()
	alice, bob := sharedWorkspace(t)
	for i := range 8 {
		if err := alice.EditVariable(bg, Env("default"), "", "KEY", "v"+string(rune('2'+i))); err != nil {
			t.Fatal(err)
		}
	}
	opened := 0
	count := func(a *App) {
		a.Storage = storagetest.Wrap(a.Storage, storagetest.Hooks{
			OpenPayload: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string, rev digest.Digest) (io.ReadCloser, error) {
				if kind == storage.KindState {
					opened++
				}
				return next.OpenPayload(ctx, kind, scope, rev)
			},
		})
	}
	count(bob)
	if got := listOK(t, bob); got["KEY"] != "v9" {
		t.Fatalf("secrets = %v", got)
	}
	if opened != 1 {
		t.Fatalf("a read of a ten-revision history opened %d ciphertexts, want the 1 head", opened)
	}

	// Two heads: both, and their merge base.
	raceOnPublish(alice, func() {
		if err := bob.AddVariable(bg, Env("default"), "", "FROM_BOB", "b"); err != nil {
			t.Error(err)
		}
	})
	if err := alice.AddVariable(bg, Env("default"), "", "FROM_ALICE", "a"); err != nil {
		t.Fatal(err)
	}
	opened = 0
	if got := listOK(t, bob); got["FROM_ALICE"] != "a" || got["FROM_BOB"] != "b" {
		t.Fatalf("secrets = %v", got)
	}
	if opened != 3 {
		t.Fatalf("a read that merges two heads opened %d ciphertexts, want 2 heads and 1 base", opened)
	}
}
