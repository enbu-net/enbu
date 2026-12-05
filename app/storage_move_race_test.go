//go:build fixture

package app

import (
	"context"
	"errors"
	"net/url"
	"sync"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

// hookStore runs before once, just before the first object of kind it
// publishes.
type hookStore struct {
	storage.Store
	kind   storage.Kind
	once   *sync.Once
	before func()
}

func (h hookStore) Publish(ctx context.Context, o storage.Object) error {
	if o.Kind == h.kind {
		h.once.Do(h.before)
	}
	return h.Store.Publish(ctx, o)
}

// hookOld makes a open oldURL through a hookStore and every other URL as usual.
func hookOld(a *App, oldURL string, kind storage.Kind, before func()) {
	var once sync.Once
	a.Runtime.OpenStorage = func(raw string) (storage.Store, error) {
		u, err := url.Parse(raw)
		if err != nil {
			return nil, err
		}
		s, err := openLocalStorage(u)
		if err != nil || raw != oldURL {
			return s, err
		}
		return hookStore{Store: s, kind: kind, once: &once, before: before}, nil
	}
}

// movingTeam is alice, an admin, and carol, a member, in oldURL, both reading
// KEY.
func movingTeam(t *testing.T, oldURL string) (alice, carol *App) {
	t.Helper()
	ctx := context.Background()
	alice = localDevice(t, nil)
	if _, err := alice.InitializeRepository(ctx, InitOptions{Storage: &oldURL}); err != nil {
		t.Fatal(err)
	}
	if err := alice.AddVariable(ctx, Env("default"), "", "KEY", "v1"); err != nil {
		t.Fatal(err)
	}
	carol = localDevice(t, alice)
	if _, err := carol.InitializeRepository(ctx, InitOptions{}); err != nil {
		t.Fatal(err)
	}
	ws, _ := carol.WorkspaceID()
	if err := alice.ApproveMember(ctx, string(carol.selfDevice(ctx, ws)), ""); err != nil {
		t.Fatal(err)
	}
	if got := listOK(t, carol); got["KEY"] != "v1" {
		t.Fatalf("carol reads %v", got)
	}
	return alice, carol
}

// A write that publishes into the old storage just after an admin moved the
// workspace was acknowledged, so every device must read it: the writer
// carries it along itself, and nobody reads the new storage without it.
func TestAWriteRacingAStorageMoveReachesTheNewStorage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	oldURL, newURL := localStorageURL(t), localStorageURL(t)
	alice, carol := movingTeam(t, oldURL)
	hookOld(carol, oldURL, storage.KindState, func() {
		if err := alice.ChangeStorage(ctx, newURL); err != nil {
			t.Error(err)
		}
	})
	if err := carol.AddVariable(ctx, Env("default"), "", "LATE", "carol"); err != nil {
		t.Fatal(err)
	}
	if got := listOK(t, alice); got["LATE"] != "carol" {
		t.Fatalf("alice, in the new storage, reads %v", got)
	}
	if got := storageOf(t, carol); got != newURL {
		t.Fatalf("carol stays in %s", got)
	}
}

// A write that lands in the old storage after the admin last looked at it
// but before the move is recorded finds no move when it checks: the admin
// looks once more after recording it and carries the write along.
func TestAWriteBeforeTheMoveIsRecordedReachesTheNewStorage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	oldURL, newURL := localStorageURL(t), localStorageURL(t)
	alice, carol := movingTeam(t, oldURL)
	hookOld(alice, oldURL, storage.KindControl, func() {
		if err := carol.AddVariable(ctx, Env("default"), "", "LATE", "carol"); err != nil {
			t.Error(err)
		}
	})
	if err := alice.ChangeStorage(ctx, newURL); err != nil {
		t.Fatal(err)
	}
	alice.Runtime.OpenStorage = nil
	if got := listOK(t, alice); got["LATE"] != "carol" {
		t.Fatalf("alice, in the new storage, reads %v", got)
	}
}

// A device that follows a move late copies what the new storage lacks, but
// never the history a compaction there removed: that would undo a purge.
func TestFollowingLateLeavesCompactedHistoryOut(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	oldURL, newURL := localStorageURL(t), localStorageURL(t)
	alice, carol := movingTeam(t, oldURL)
	if err := alice.AddVariable(ctx, Env("default"), "", "MORE", "v2"); err != nil {
		t.Fatal(err)
	}
	if err := alice.ChangeStorage(ctx, newURL); err != nil {
		t.Fatal(err)
	}
	// A compaction deletes what the one before it listed.
	for range 2 {
		if _, err := alice.CompactHistory(ctx, "default", 1); err != nil {
			t.Fatal(err)
		}
	}
	u, err := url.Parse(newURL)
	if err != nil {
		t.Fatal(err)
	}
	target, err := openLocalStorage(u)
	if err != nil {
		t.Fatal(err)
	}
	count := func() int {
		scopes, err := target.Scopes(ctx)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, scope := range scopes {
			revs, err := target.Discover(ctx, storage.KindState, scope)
			if err != nil {
				t.Fatal(err)
			}
			n += len(revs)
		}
		return n
	}
	compacted := count()
	t.Logf("%d revisions after compacting", compacted)
	if got := listOK(t, carol); got["MORE"] != "v2" {
		t.Fatalf("carol reads %v", got)
	}
	if got := count(); got != compacted {
		t.Fatalf("following brought back compacted history: %d revisions, %d after the compaction", got, compacted)
	}
}

// offlineStates fails every revision head as an unreachable network would.
type offlineStates struct{ storage.Store }

var errOffline = errors.New("network unreachable")

func (c offlineStates) FetchHead(ctx context.Context, kind storage.Kind, scope string, rev digest.Digest) ([]byte, error) {
	if kind == storage.KindState {
		return nil, errOffline
	}
	return c.Store.FetchHead(ctx, kind, scope, rev)
}

func (c offlineStates) Discover(ctx context.Context, kind storage.Kind, scope string) ([]digest.Digest, error) {
	if kind == storage.KindState {
		return nil, errOffline
	}
	return c.Store.Discover(ctx, kind, scope)
}

// A device whose follow cannot reach an environment it accepted reports the
// failure and stays: listing what to copy asks the policy about this device
// before the session holds its keys.
func TestAFollowThatCannotReadAnEnvironmentFails(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	oldURL, newURL := localStorageURL(t), localStorageURL(t)
	alice, carol := movingTeam(t, oldURL)
	if err := alice.ChangeStorage(ctx, newURL); err != nil {
		t.Fatal(err)
	}
	carol.Runtime.OpenStorage = func(raw string) (storage.Store, error) {
		u, err := url.Parse(raw)
		if err != nil {
			return nil, err
		}
		s, err := openLocalStorage(u)
		if err != nil || raw != oldURL {
			return s, err
		}
		return offlineStates{s}, nil
	}
	if _, err := carol.ListMembers(ctx); !errors.Is(err, errOffline) {
		t.Fatalf("a follow that could not reach an environment: %v", err)
	}
	if got := storageOf(t, carol); got != oldURL {
		t.Fatalf("carol moved to %s without what she accepted", got)
	}
}
