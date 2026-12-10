package app

import (
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

// A write that a compaction stranded is written again in a revision that also
// replaces the stranded one, so a device that reads as soon as it lands sees
// no conflict, and no withdrawal follows.
func TestARewrittenWriteReplacesTheStrandedOne(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	n := 0
	bob.Storage = storagetest.Wrap(bob.Storage, storagetest.Hooks{
		Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
			if o.Kind != storage.KindState {
				return next.Publish(ctx, o)
			}
			n++
			if n == 1 {
				if err := alice.EditVariable(bg, Env("default"), "", "KEY", "later"); err != nil {
					t.Error(err)
				}
				if _, err := alice.CompactHistory(bg, "default", 1); err != nil {
					t.Error(err)
				}
			}
			if err := next.Publish(ctx, o); err != nil || n != 2 {
				return err
			}
			got, err := alice.ListVariables(bg, "default", "")
			if err != nil {
				t.Errorf("alice reads the rewrite: %v", err)
			} else if got["KEY"] != "later" || got["FROM_BOB"] != "b" {
				t.Errorf("alice reads %v", got)
			}
			return nil
		},
	})
	if err := bob.AddVariable(bg, Env("default"), "", "FROM_BOB", "b"); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("bob published %d states, want the stranded one and its rewrite", n)
	}
}

// A call that gives up after a compaction stranded its write withdraws the
// stranded revision, so other devices read no conflict from it.
func TestAGivenUpWriteWithdrawsTheStrandedOne(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	n := 0
	bob.Storage = storagetest.Wrap(bob.Storage, storagetest.Hooks{
		Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
			if o.Kind != storage.KindState {
				return next.Publish(ctx, o)
			}
			n++
			switch n {
			case 1:
				if err := alice.EditVariable(bg, Env("default"), "", "KEY", "later"); err != nil {
					t.Error(err)
				}
				compactAndDelete(t, alice)
			case 2:
				return errors.New("the rewrite fails")
			}
			return next.Publish(ctx, o)
		},
	})
	if err := bob.AddVariable(bg, Env("default"), "", "FROM_BOB", "b"); err == nil {
		t.Fatal("bob's write succeeded")
	}
	if n != 3 {
		t.Fatalf("bob published %d states, want the stranded one, the failed rewrite and the withdrawal", n)
	}
	if got := listOK(t, alice); got["KEY"] != "later" || got["FROM_BOB"] != "" {
		t.Fatalf("alice reads %v", got)
	}
}

// A withdrawal that finds the other heads conflicting among themselves still
// replaces the stranded revision: it keeps one of those heads as it is, so
// readers see their conflict and nothing of the stranded one.
func TestAStrandedWriteIsWithdrawnWhileOthersConflict(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	carol := approved(t, alice)
	before := readOK(t, alice).heads[0].Digest
	if err := alice.EditVariable(bg, Env("default"), "", "KEY", "later"); err != nil {
		t.Fatal(err)
	}
	compactAndDelete(t, alice)
	env := func(text string) map[string]string {
		return map[string]string{environment.FilePrefix + ".env": base64.StdEncoding.EncodeToString([]byte(text))}
	}
	publishConcurrent(t, alice, carol, env("KEY=later\nX=a\n"), env("KEY=later\nX=c\n"))

	s, err := bob.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	resource := s.resource("default")
	// Bob's write on the head the compaction removed.
	cipher, err := encryptForTest(s, resource, env("KEY=old\nFROM_BOB=b\n"))
	if err != nil {
		t.Fatal(err)
	}
	stranded := publishRevisionAt(t, bob.Storage, bob, s.workspace, resource, s.head.Digest, cipher, 1700000100, before)
	if got := s.withdrawStranded(bg, resource, map[digest.Digest]bool{stranded: true}); !got[stranded] {
		t.Fatalf("withdrew %v, want the stranded revision", got)
	}

	read := readOK(t, alice)
	var keys []string
	for _, c := range read.conflicts {
		keys = append(keys, c.Key)
	}
	if !slices.Equal(keys, []string{"X"}) {
		t.Fatalf("alice reads conflicts on %v, want only alice's and carol's on X", keys)
	}
	if doc, err := read.content.Document(".env"); err != nil || doc.Values()["FROM_BOB"] != "" {
		t.Fatalf("alice reads bob's withdrawn variable: %v %v", doc, err)
	}
}

// readOK is a's read of the default environment, conflicts included.
func readOK(t *testing.T, a *App) *resourceRead {
	t.Helper()
	s, err := a.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	read, err := s.readResource(bg, s.resource("default"), false)
	if err != nil {
		t.Fatal(err)
	}
	return read
}

// A write whose attempts ran out reports a conflict only when nothing it
// published counts for readers: a revision still kept means the change took
// effect, and a stranded one is withdrawn first.
func TestAGivenUpWriteFailsOnlyWhenNothingOfItIsKept(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	head := readOK(t, alice).heads[0].Digest
	giveUp := func(published ...digest.Digest) ([]digest.Digest, error) {
		s, err := alice.openSession(bg)
		if err != nil {
			t.Fatal(err)
		}
		w := &write{app: alice, s: s, req: writeRequest{resource: s.resource("default")}, published: published, stranded: map[digest.Digest]bool{}}
		defer w.close(bg)
		return w.giveUp(bg, apperr.New(apperr.CodeConflict, "gave up", nil))
	}
	if got, err := giveUp(head); err != nil || !slices.Equal(got, []digest.Digest{head}) {
		t.Fatalf("a kept revision: %v %v, want it to count", got, err)
	}
	if _, err := giveUp(); !apperr.Is(err, apperr.CodeConflict) {
		t.Fatalf("nothing published: %v, want conflict", err)
	}
}

// compactAndDelete compacts a's default environment to its head and deletes
// what that removed at once, as a second compaction does: a write that a
// listing hid from both is built on revisions storage no longer holds.
func compactAndDelete(t *testing.T, a *App) {
	t.Helper()
	for range 2 {
		if _, err := a.CompactHistory(bg, "default", 1); err != nil {
			t.Error(err)
		}
	}
}
