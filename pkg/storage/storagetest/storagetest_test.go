package storagetest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

func TestHooksInterceptAndPassThrough(t *testing.T) {
	ctx := context.Background()
	base := NewMemory()
	boom := errors.New("boom")
	var published int
	wrapped := Wrap(base, Hooks{
		Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
			published++
			if published == 1 {
				return boom
			}
			return next.Publish(ctx, o)
		},
		Discover: func(context.Context, storage.Store, storage.Kind, string) ([]digest.Digest, error) {
			return nil, nil // stale listing
		},
	})
	o := Object(storage.KindControl, "", "head", "")
	if err := wrapped.Publish(ctx, o); !errors.Is(err, boom) {
		t.Fatalf("first publish: %v", err)
	}
	if err := wrapped.Publish(ctx, o); err != nil {
		t.Fatal(err)
	}
	if revs, _ := wrapped.Discover(ctx, storage.KindControl, ""); len(revs) != 0 {
		t.Fatal("hook did not hide the revision")
	}
	if revs, _ := base.Discover(ctx, storage.KindControl, ""); len(revs) != 1 {
		t.Fatal("the base store lost the revision")
	}
	if _, err := wrapped.FetchHead(ctx, o.Kind, o.Scope, o.Rev); err != nil {
		t.Fatalf("fetch passes through: %v", err)
	}
}

type cannotDelete struct{ storage.Store }

func (cannotDelete) CanDelete() bool { return false }

func TestWrapForwardsCanDelete(t *testing.T) {
	if !storage.CanDelete(Wrap(NewMemory(), Hooks{})) {
		t.Fatal("a wrapped memory store must report that it can delete")
	}
	if storage.CanDelete(Wrap(cannotDelete{NewMemory()}, Hooks{})) {
		t.Fatal("a wrapper must pass on that its store cannot delete")
	}
}

func TestWrapForwardsListingLag(t *testing.T) {
	if got := storage.ListingLag(Wrap(NewMemory(), Hooks{})); got != 0 {
		t.Fatalf("lag = %v", got)
	}
	if got := storage.ListingLag(storage.WithHeadCache(Wrap(NewMemory(), Hooks{ListingLag: time.Minute}), t.TempDir())); got != time.Minute {
		t.Fatalf("lag through the head cache = %v", got)
	}
}
