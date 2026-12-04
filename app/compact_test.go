package app

import (
	"context"
	"maps"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

func editTimes(t *testing.T, a *App, n int) {
	t.Helper()
	for i := range n {
		if err := a.EditVariable(bg, Env("default"), "", "KEY", "v"+string(rune('a'+i))); err != nil {
			t.Fatal(err)
		}
	}
}

func compactionRecords(t *testing.T, a *App) []digest.Digest {
	t.Helper()
	s, err := a.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	return s.head.CompactionRecords(s.resource("default"))
}

// A device that accepted a revision the compaction removed reads on: the
// record in force excuses the revision storage no longer shows.
func TestCompactionKeepsTheLatestAndOtherDevicesAccept(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	if got := listOK(t, bob); got["KEY"] != "v1" { // bob accepts the current head
		t.Fatalf("bob reads %v", got)
	}
	editTimes(t, alice, 4)
	before := len(revisionsOf(t, alice, "default"))

	result, err := alice.CompactHistory(bg, "default", 2)
	if err != nil {
		t.Fatal(err)
	}
	if result.Kept != 2 || result.Removed != before-2 || result.Deleted != 0 {
		t.Fatalf("result = %+v, want 2 kept of %d and nothing deleted yet", result, before)
	}
	if got := listOK(t, bob); got["KEY"] != "vd" {
		t.Fatalf("bob before the deletion reads %v", got)
	}
	// The next compaction deletes what the first one listed.
	if result, err = alice.CompactHistory(bg, "default", 2); err != nil || result.Removed != 0 || result.Deleted != before-2 {
		t.Fatalf("second compaction = %+v, %v, want %d deleted", result, err, before-2)
	}
	if left := revisionsOf(t, alice, "default"); len(left) != 2 {
		t.Fatalf("revisions left = %d", len(left))
	}
	if len(compactionRecords(t, alice)) != 1 {
		t.Fatal("no compaction record")
	}
	if got := listOK(t, bob); got["KEY"] != "vd" {
		t.Fatalf("bob after compaction reads %v", got)
	}
	if entries, err := bob.ListHistory(bg, "default"); err != nil || len(entries) != 2 {
		t.Fatalf("history after compaction = %v, %v", entries, err)
	}
	if err := bob.AddVariable(bg, Env("default"), "", "NEW", "1"); err != nil {
		t.Fatal(err)
	}
	if got := listOK(t, alice); got["NEW"] != "1" || got["KEY"] != "vd" {
		t.Fatalf("alice reads %v", got)
	}
}

// The record is what makes a deletion acceptable: deleting the same revisions
// without one is a rollback to a device that accepted one of them.
func TestDeletingWithoutARecordIsARollback(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	listOK(t, bob)
	accepted := revisionsOf(t, bob, "default")
	editTimes(t, alice, 2)
	s, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	scope := storage.StateScope(s.workspace, s.resource("default"))
	s.Close()
	for _, d := range accepted {
		if err := alice.Storage.Delete(bg, storage.KindState, scope, d); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := bob.ListVariables(bg, "default", ""); !apperr.Is(err, apperr.CodeRollback) {
		t.Fatalf("error = %v, want rollback", err)
	}
}

// Two compactions in a row: a device offline across both is excused through
// the second record, which removed the first one's floor.
func TestRepeatedCompactionsChainTheirRecords(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	listOK(t, bob)
	editTimes(t, alice, 3)
	if _, err := alice.CompactHistory(bg, "default", 2); err != nil {
		t.Fatal(err)
	}
	editTimes(t, alice, 3)
	if _, err := alice.CompactHistory(bg, "default", 1); err != nil {
		t.Fatal(err)
	}
	// What the second compaction lists, the next one deletes.
	if _, err := alice.CompactHistory(bg, "default", 1); err != nil {
		t.Fatal(err)
	}
	if left := revisionsOf(t, alice, "default"); len(left) != 1 {
		t.Fatalf("revisions left = %d", len(left))
	}
	if got := listOK(t, bob); got["KEY"] != "vc" {
		t.Fatalf("bob reads %v", got)
	}
}

// A compaction that never saw a revision deleted what it was built on, so its
// merge base is gone (a listing hid the revision from two compactions). It is an acknowledged write all the same: it is merged
// against every head as a possible base, so a key the heads hold differently is
// a conflict, a key they agree on is not, and resolving settles it.
func TestARevisionBuiltOnRemovedHistoryConflicts(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	for _, key := range []string{"SAME", "GONE"} {
		if err := alice.AddVariable(bg, Env("default"), "", key, "1"); err != nil {
			t.Fatal(err)
		}
	}
	old := revisionsOf(t, alice, "default")
	editTimes(t, alice, 3)
	// The second compaction deletes what the first one listed.
	for range 2 {
		if _, err := alice.CompactHistory(bg, "default", 1); err != nil {
			t.Fatal(err)
		}
	}
	s, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := encryptForTest(s, s.resource("default"), map[string]string{"KEY": "late", "SAME": "1"})
	if err != nil {
		t.Fatal(err)
	}
	publishRevision(t, alice.Storage, alice, s.workspace, s.resource("default"), s.head.Digest, cipher, old...)
	s.Close()
	// The late revision deleted GONE: against an empty base that would read
	// as the other head adding it, and the deletion would be lost silently.
	set, err := alice.ListConflicts(bg, "default")
	if err != nil || len(set.Conflicts) != 2 || set.Conflicts[0].Key != "GONE" || set.Conflicts[1].Key != "KEY" {
		t.Fatalf("conflicts = %+v %v", set, err)
	}
	choices := []ConflictChoice{{Key: "GONE", Delete: true}, {Key: "KEY", Value: "late"}}
	if err := alice.ResolveConflicts(bg, "default", set.Heads, choices); err != nil {
		t.Fatal(err)
	}
	if got := listOK(t, alice); got["KEY"] != "late" || got["SAME"] != "1" || got["GONE"] != "" {
		t.Fatalf("reads %v", got)
	}
}

// A revision written on history a compaction lists keeps its merge base: the
// compaction leaves those revisions for the next one to delete, so readers
// merge the late revision like any other, and only what it changed differently
// conflicts.
func TestARevisionBuiltOnListedHistoryMergesAgainstItsBase(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	for _, key := range []string{"SAME", "GONE"} {
		if err := alice.AddVariable(bg, Env("default"), "", key, "1"); err != nil {
			t.Fatal(err)
		}
	}
	old := revisionsOf(t, alice, "default")
	editTimes(t, alice, 3)
	if _, err := alice.CompactHistory(bg, "default", 1); err != nil {
		t.Fatal(err)
	}
	s, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := encryptForTest(s, s.resource("default"), map[string]string{"KEY": "late", "SAME": "1"})
	if err != nil {
		t.Fatal(err)
	}
	publishRevision(t, alice.Storage, alice, s.workspace, s.resource("default"), s.head.Digest, cipher, old...)
	s.Close()
	set, err := alice.ListConflicts(bg, "default")
	if err != nil || len(set.Conflicts) != 1 || set.Conflicts[0].Key != "KEY" {
		t.Fatalf("conflicts = %+v %v, want only KEY", set, err)
	}
}

func TestCompactionChecks(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	if _, err := alice.CompactHistory(bg, "default", 0); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("keep 0: %v", err)
	}
	if _, err := bob.CompactHistory(bg, "default", 1); !apperr.Is(err, apperr.CodeAccessDenied) {
		t.Fatalf("a member compacted: %v", err)
	}
	if err := alice.AddVariable(bg, Env("default"), "", "OLDER", "1"); err != nil {
		t.Fatal(err)
	}
	storeReal := alice.Storage
	alice.Storage = noDelete{storeReal}
	if _, err := alice.CompactHistory(bg, "default", 1); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("a backend that cannot delete: %v", err)
	}
	alice.Storage = storeReal

	// Nothing older than what is kept: nothing to do.
	n := len(revisionsOf(t, alice, "default"))
	result, err := alice.CompactHistory(bg, "default", n+5)
	if err != nil || result.Removed != 0 || result.Kept != n {
		t.Fatalf("result = %+v, %v", result, err)
	}
	if len(compactionRecords(t, alice)) != 0 {
		t.Fatal("a compaction that removed nothing published a record")
	}

	// Concurrent heads are merged first.
	publishConcurrent(t, alice, bob, map[string]string{"A": "1"}, map[string]string{"B": "1"})
	if _, err := alice.CompactHistory(bg, "default", 1); !apperr.Is(err, apperr.CodeConflict) {
		t.Fatalf("compacting concurrent heads: %v", err)
	}
}

// publishConcurrent publishes one revision by each of a and b on top of the
// current head, leaving two heads.
func publishConcurrent(t *testing.T, a, b *App, fromA, fromB map[string]string) {
	t.Helper()
	s, err := a.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	resource := s.resource("default")
	read, err := s.readResource(bg, resource, false)
	if err != nil || len(read.heads) != 1 {
		t.Fatalf("read before the concurrent writes: %v", err)
	}
	head := read.heads[0].Digest
	for i, w := range []struct {
		who     *App
		secrets map[string]string
	}{{a, fromA}, {b, fromB}} {
		secrets := map[string]string{}
		maps.Copy(secrets, read.content)
		maps.Copy(secrets, w.secrets)
		cipher, err := encryptForTest(s, resource, secrets)
		if err != nil {
			t.Fatal(err)
		}
		publishRevisionAt(t, a.Storage, w.who, s.workspace, resource, s.head.Digest, cipher, 1700000000+int64(i), head)
	}
}

// Heads written on top of the floor after a compaction merge like before: the
// floor is their merge base, and the parents it names below itself are excused.
func TestConcurrentHeadsMergeAfterCompaction(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	editTimes(t, alice, 3)
	if _, err := alice.CompactHistory(bg, "default", 1); err != nil {
		t.Fatal(err)
	}
	publishConcurrent(t, alice, bob, map[string]string{"A": "1"}, map[string]string{"B": "2"})
	for name, who := range map[string]*App{"alice": alice, "bob": bob} {
		if got := listOK(t, who); got["A"] != "1" || got["B"] != "2" || got["KEY"] != "vc" {
			t.Fatalf("%s reads %v", name, got)
		}
	}
	if err := SyncEnvironment(bg, alice, "default"); err != nil {
		t.Fatal(err)
	}
	if got := listOK(t, bob); got["A"] != "1" || got["B"] != "2" {
		t.Fatalf("bob after sync reads %v", got)
	}
}

// Revisions that fail verification are deleted too, without a record.
func TestCompactionDeletesUnverifiableRevisions(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	editTimes(t, alice, 1)
	s, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	scope := storage.StateScope(s.workspace, s.resource("default"))
	s.Close()
	junk := storagetest.Object(storage.KindState, scope, "junk", "cipher")
	if err := alice.Storage.Publish(bg, junk); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.CompactHistory(bg, "default", 1); err != nil {
		t.Fatal(err)
	}
	for _, d := range revisionsOf(t, alice, "default") {
		if d == junk.Rev {
			t.Fatal("junk revision kept")
		}
	}
}

// Only revisions storage serves and verification rejects are deleted as junk.
// One that cannot be fetched right now, and one published after the read, stay.
func TestCompactionKeepsRevisionsItCannotJudge(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	editTimes(t, alice, 2)
	s, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	resource := s.resource("default")
	scope := storage.StateScope(s.workspace, resource)
	read, err := s.readResource(bg, resource, false)
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := encryptForTest(s, resource, map[string]string{"KEY": "vb", "LATE": "1"})
	if err != nil {
		t.Fatal(err)
	}
	control := s.head.Digest
	s.Close()
	unreachable := storagetest.Object(storage.KindState, scope, "unreachable", "cipher")
	if err := alice.Storage.Publish(bg, unreachable); err != nil {
		t.Fatal(err)
	}

	storeReal := alice.Storage
	var late digest.Digest
	listings := 0
	alice.Storage = storagetest.Wrap(storeReal, storagetest.Hooks{
		FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string, rev digest.Digest) ([]byte, error) {
			if rev == unreachable.Rev {
				return nil, storage.ErrNotFound
			}
			return next.FetchHead(ctx, kind, scope, rev)
		},
		Discover: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string) ([]digest.Digest, error) {
			if kind == storage.KindState {
				if listings++; listings == 2 { // the compaction's own listing, after its read
					late = publishRevision(t, storeReal, bob, read.heads[0].Workspace, resource, control, cipher, read.heads[0].Digest)
				}
			}
			return next.Discover(ctx, kind, scope)
		},
	})
	if _, err := alice.CompactHistory(bg, "default", 1); err != nil {
		t.Fatal(err)
	}
	alice.Storage = storeReal
	left := map[digest.Digest]bool{}
	for _, d := range revisionsOf(t, alice, "default") {
		left[d] = true
	}
	if late == "" || !left[late] || !left[unreachable.Rev] {
		t.Fatalf("late %s kept %v, unreachable kept %v", late, left[late], left[unreachable.Rev])
	}
	if got := listOK(t, alice); got["LATE"] != "1" {
		t.Fatalf("reads %v", got)
	}
}

func TestCompactionKeepsRevisionsUnderNewControl(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	if err := alice.SetRole(bg, mustMember(t, alice, bob).DeviceID, "admin", "", true); err != nil {
		t.Fatal(err)
	}
	carol := newDevice(t, bob)
	request := requestJoin(t, carol)
	editTimes(t, alice, 2)
	listings := 0
	alice.Storage = storagetest.Wrap(alice.Storage, storagetest.Hooks{
		Discover: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string) ([]digest.Digest, error) {
			if kind == storage.KindState {
				listings++
				// The listing that finds the environment, the read, then the
				// compaction's own listing.
				if listings == 3 {
					if err := bob.ApproveMember(ctx, request.DeviceID, ""); err != nil {
						t.Fatal(err)
					}
					if err := bob.AddVariable(ctx, Env("default"), "", "LATE", "new"); err != nil {
						t.Fatal(err)
					}
				}
			}
			return next.Discover(ctx, kind, scope)
		},
	})
	if _, err := alice.CompactHistory(bg, "default", 1); err != nil {
		t.Fatal(err)
	}
	if got := listOK(t, bob)["LATE"]; got != "new" {
		t.Fatalf("the successful update was lost: LATE = %q", got)
	}
}

// A re-encryption is hidden while its parent is readable. Once compaction
// removes that parent, warm and cold caches must both show the retained state.
func TestCompactionMakesCachedRepeatVisible(t *testing.T) {
	t.Parallel()
	a := newAlice(t)
	if err := SyncEnvironment(bg, a, "default"); err != nil {
		t.Fatal(err)
	}
	if entries, err := a.ListHistory(bg, "default"); err != nil || len(entries) != 1 {
		t.Fatalf("history before compaction = %v, %v", entries, err)
	}
	if _, err := a.CompactHistory(bg, "default", 1); err != nil {
		t.Fatal(err)
	}
	warm, err := a.ListHistory(bg, "default")
	if err != nil || len(warm) != 1 {
		t.Fatalf("warm history = %v, %v", warm, err)
	}
	a.DataDir = t.TempDir()
	cold, err := a.ListHistory(bg, "default")
	if err != nil || len(cold) != 1 || warm[0].Tag != cold[0].Tag {
		t.Fatalf("cold history = %v, %v; warm = %v", cold, err, warm)
	}
}

// A write that lands below the floor of a compaction that ran meanwhile is
// written again on what the compaction keeps, and the stranded revision is
// then merged in without its content, so no device is left with a head it
// must merge without a base.
func TestAStrandedWriteIsReplaced(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	raceOnPublish(bob, func() {
		if err := alice.EditVariable(bg, Env("default"), "", "KEY", "later"); err != nil {
			t.Error(err)
		}
		if _, err := alice.CompactHistory(bg, "default", 1); err != nil {
			t.Error(err)
		}
	})
	if err := bob.AddVariable(bg, Env("default"), "", "FROM_BOB", "b"); err != nil {
		t.Fatal(err)
	}
	for name, who := range map[string]*App{"alice": alice, "bob": bob} {
		if got := listOK(t, who); got["KEY"] != "later" || got["FROM_BOB"] != "b" {
			t.Fatalf("%s reads %v", name, got)
		}
		s, err := who.openSession(bg)
		if err != nil {
			t.Fatal(err)
		}
		sv, err := s.loadResource(bg, s.resource("default"))
		s.Close()
		if err != nil {
			t.Fatal(err)
		}
		if len(sv.Heads) != 1 || len(sv.Heads[0].Parents) != 2 {
			t.Fatalf("%s sees heads %v", name, sv.Heads)
		}
	}
}

// Each compaction replaces the records it read, so a read never meets more
// records than it accepts however often an environment is compacted. A device
// offline across every compaction is excused by the latest records alone.
func TestRepeatedCompactionsKeepOneRecordSet(t *testing.T) {
	t.Parallel()
	limit := 1
	alice := newAlice(t)
	alice.Limits.Compactions = limit
	bob := approved(t, alice)
	bob.Limits.Compactions = limit
	listOK(t, bob) // bob accepts the first revision, then stays offline
	for round := range 5 {
		editTimes(t, alice, 2)
		result, err := alice.CompactHistory(bg, "default", 1)
		if err != nil {
			t.Fatalf("compaction %d: %v", round, err)
		}
		// Each deletes what the one before it listed.
		if result.Removed < 2 || round > 0 && result.Deleted < 2 {
			t.Fatalf("compaction %d removed %d", round, result.Removed)
		}
		if got := len(compactionRecords(t, alice)); got != 1 {
			t.Fatalf("after compaction %d there are %d records", round, got)
		}
		if got := listOK(t, alice); got["KEY"] != "vb" {
			t.Fatalf("alice reads %v after compaction %d", got, round)
		}
	}
	if got := listOK(t, bob); got["KEY"] != "vb" {
		t.Fatalf("bob reads %v", got)
	}
}

// Records that do not count (their floor is gone) stay. A compaction that
// would leave more records than a read accepts publishes and deletes nothing,
// and the environment stays readable and compactable.
func TestCompactionRefusesToLeaveTooManyRecords(t *testing.T) {
	t.Parallel()
	limit := 2
	alice := newAlice(t)
	alice.Limits.Compactions = limit
	editTimes(t, alice, 2)
	s, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	resource := s.resource("default")
	var records []digest.Digest
	for _, name := range []string{"a", "b"} {
		gone := digest.SHA384.FromString("floor-" + name)
		published, err := s.publishCompaction(bg, resource, gone, []digest.Digest{digest.SHA384.FromString("removed-" + name)})
		if err != nil {
			t.Fatal(err)
		}
		records = append(records, published...)
	}
	if err := s.setCompactions(bg, resource, records, "testing"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	before := revisionsOf(t, alice, "default")
	if _, err := alice.CompactHistory(bg, "default", 1); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("compaction leaving 3 records: %v", err)
	}
	if got := len(compactionRecords(t, alice)); got != 2 {
		t.Fatalf("records after the refused compaction = %d", got)
	}
	if after := revisionsOf(t, alice, "default"); len(after) != len(before) {
		t.Fatalf("revisions %d -> %d", len(before), len(after))
	}
	listOK(t, alice)
	alice.Limits.Compactions = 3
	if _, err := alice.CompactHistory(bg, "default", 1); err != nil {
		t.Fatal(err)
	}
	listOK(t, alice)
}
