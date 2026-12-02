package app

import (
	"context"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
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
				if _, err := alice.CompactHistory(bg, "default", 1); err != nil {
					t.Error(err)
				}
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
