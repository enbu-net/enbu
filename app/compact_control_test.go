package app

import (
	"context"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// A removed admin still holds its signing key and storage access. A record it
// publishes afterwards, and a Control it signs on the older Control where it
// was an admin, put nothing in force: the merge discards its branch, so the
// newest revision it deleted is a rollback rather than an older value read as
// current.
func TestARemovedAdminCannotExcuseARollback(t *testing.T) {
	alice := newAlice(t)
	bob := approved(t, alice)
	if err := alice.SetAdmin(bg, mustMember(t, alice, bob).DeviceID, true); err != nil {
		t.Fatal(err)
	}
	editTimes(t, alice, 2)
	s, err := bob.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	old := s.head
	resource := s.resource("default")
	sv, err := s.loadResource(bg, resource)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	current := sv.Heads[0].Digest
	floor := sv.Heads[0].Parents[0]
	listOK(t, alice) // alice accepts the newest revision
	if err := alice.RemoveMember(bg, mustMember(t, alice, bob).DeviceID); err != nil {
		t.Fatal(err)
	}
	cfg, err := bob.loadProject()
	if err != nil {
		t.Fatal(err)
	}
	record := wsp.Compaction{Workspace: cfg.WorkspaceID, Resource: resource, Floor: floor, Removed: []digest.Digest{current}}
	blob, err := wsp.EncodeCompaction(record)
	if err != nil {
		t.Fatal(err)
	}
	rev := digest.FromBytes(blob)
	if err := bob.Storage.Publish(bg, storage.Object{Kind: storage.KindCompaction, Scope: record.Scope(), Rev: rev, Head: blob}); err != nil {
		t.Fatal(err)
	}
	signer, err := loadSigner(bob, cfg.WorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	forged := old.Control
	forged.Parents, forged.Height, forged.Author = []digest.Digest{old.Digest}, old.Height+1, signer.Public().DeviceID()
	forged.SetCompactionRecords(resource, []digest.Digest{rev})
	control, err := wsp.SignControl(forged, signer)
	if err != nil {
		t.Fatal(err)
	}
	if err := bob.Storage.Publish(bg, storage.Object{Kind: storage.KindControl, Rev: digest.FromBytes(control), Head: control}); err != nil {
		t.Fatal(err)
	}
	if err := bob.Storage.Delete(bg, storage.KindState, record.Scope(), current); err != nil {
		t.Fatal(err)
	}
	// alice is an admin of both heads and joins them, then re-encrypts, which
	// fails on the missing revision; the forged record stays out of force.
	if _, err := alice.ListSecrets(bg, "default"); !apperr.Is(err, apperr.CodeReencryptIncomplete) {
		t.Fatalf("read joining the removed admin's Control: %v", err)
	}
	if _, err := alice.ListSecrets(bg, "default"); !apperr.Is(err, apperr.CodeRollback) {
		t.Fatalf("read after the removed admin's compaction: %v", err)
	}
	if got := compactionRecords(t, alice); len(got) != 0 {
		t.Fatalf("records in force = %v", got)
	}
}

// Records an admin put in force stay in force after it is removed: a device
// offline since before the compaction reads on.
func TestRecordsOfARemovedAdminStayInForce(t *testing.T) {
	alice := newAlice(t)
	bob := approved(t, alice)
	if err := alice.SetAdmin(bg, mustMember(t, alice, bob).DeviceID, true); err != nil {
		t.Fatal(err)
	}
	carol := approved(t, alice)
	listOK(t, carol) // carol accepts the first revision, then stays offline
	editTimes(t, bob, 3)
	if result, err := bob.CompactHistory(bg, "default", 1); err != nil || result.Removed == 0 {
		t.Fatalf("compaction = %+v, %v", result, err)
	}
	if err := alice.RemoveMember(bg, mustMember(t, alice, bob).DeviceID); err != nil {
		t.Fatal(err)
	}
	if got := len(compactionRecords(t, carol)); got != 1 {
		t.Fatalf("records in force after the removal = %d", got)
	}
	if got := listOK(t, carol); got["KEY"] != "vc" {
		t.Fatalf("carol reads %v", got)
	}
}

// Records no Control lists, however many, change nothing: reads and
// compactions fetch only the listed ones by name.
func TestUnlistedRecordsAreIgnored(t *testing.T) {
	old := wsp.MaxCompactions
	wsp.MaxCompactions = 1
	t.Cleanup(func() { wsp.MaxCompactions = old })
	alice := newAlice(t)
	bob := approved(t, alice)
	listOK(t, bob)
	editTimes(t, alice, 2)
	s, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	resource := s.resource("default")
	sv, err := s.loadResource(bg, resource)
	if err != nil {
		t.Fatal(err)
	}
	accepted := slices.DeleteFunc(revisionsOf(t, alice, "default"), func(d digest.Digest) bool { return d == sv.Heads[0].Digest })[0]
	for i := range 3 {
		// They even name a revision bob accepted.
		if _, err := s.publishCompaction(bg, resource, sv.Heads[0].Digest, []digest.Digest{digest.FromString(string(rune('a' + i))), accepted}); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	if _, err := alice.CompactHistory(bg, "default", 1); err != nil {
		t.Fatal(err)
	}
	if got := len(compactionRecords(t, alice)); got != 1 {
		t.Fatalf("records in force = %d", got)
	}
	if got := listOK(t, bob); got["KEY"] != "vb" {
		t.Fatalf("bob reads %v", got)
	}
}

// Purging an environment drops its records from the Control and storage.
func TestPurgeDropsTheRecords(t *testing.T) {
	alice := newAlice(t)
	if err := alice.CreateEnvironment("staging"); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"a", "b", "c"} {
		if err := alice.AddSecret(bg, "staging", "K"+v, v); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := alice.CompactHistory(bg, "staging", 1); err != nil {
		t.Fatal(err)
	}
	s, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	resource := s.resource("staging")
	records := s.head.CompactionRecords(resource)
	s.Close()
	if len(records) != 1 {
		t.Fatalf("records before the purge = %v", records)
	}
	junk, err := wsp.EncodeCompaction(wsp.Compaction{Workspace: s.workspace, Resource: resource, Floor: digest.FromString("f"), Removed: []digest.Digest{digest.FromString("r")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := alice.Storage.Publish(bg, storage.Object{Kind: storage.KindCompaction, Scope: storage.StateScope(s.workspace, resource), Rev: digest.FromBytes(junk), Head: junk}); err != nil {
		t.Fatal(err)
	}
	if err := alice.SwitchEnvironment("default"); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.DeleteEnvironment(bg, "staging", true); err != nil {
		t.Fatal(err)
	}
	s, err = alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := s.head.CompactionRecords(resource); len(got) != 0 {
		t.Fatalf("records after the purge = %v", got)
	}
	cfg, err := alice.loadProject()
	if err != nil {
		t.Fatal(err)
	}
	left, err := alice.Storage.Discover(bg, storage.KindCompaction, storage.StateScope(cfg.WorkspaceID, resource))
	if err != nil || len(left) != 0 {
		t.Fatalf("stored records after the purge = %v, %v", left, err)
	}
}

// A Control published right after a compaction's own can list other records,
// as a fork resolution discarding a removed author's branch does. The
// compaction then deletes nothing.
func TestCompactionStopsWhenItsRecordsLeaveForce(t *testing.T) {
	alice := newAlice(t)
	bob := approved(t, alice)
	if err := alice.SetAdmin(bg, mustMember(t, alice, bob).DeviceID, true); err != nil {
		t.Fatal(err)
	}
	editTimes(t, alice, 3)
	before := revisionsOf(t, alice, "default")
	done := false
	alice.Storage = storagetest.Wrap(alice.Storage, storagetest.Hooks{
		Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
			if err := next.Publish(ctx, o); err != nil || o.Kind != storage.KindControl || done {
				return err
			}
			done = true
			s, err := bob.openSession(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if err := s.setCompactions(ctx, s.resource("default"), nil, "testing"); err != nil {
				t.Fatal(err)
			}
			return nil
		},
	})
	if _, err := alice.CompactHistory(bg, "default", 1); !apperr.Is(err, apperr.CodeConflict) {
		t.Fatalf("compaction whose records left force: %v", err)
	}
	if after := revisionsOf(t, alice, "default"); len(after) != len(before) {
		t.Fatalf("revisions %d -> %d", len(before), len(after))
	}
	listOK(t, alice)
}
