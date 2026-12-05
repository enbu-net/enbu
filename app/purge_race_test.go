//go:build fixture

package app

import (
	"context"
	"fmt"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/storage"
)

// raceSetup is a team whose environment "a" holds KEY=v1, which carol has
// read, and a hook on carol's (or alice's) storage that runs race just before
// the at-th listing of a's revisions.
func raceSetup(t *testing.T) (alice, carol *App, scope string) {
	t.Helper()
	ctx := context.Background()
	alice, carol = movingTeam(t, localStorageURL(t))
	if err := alice.CreateEnvironment(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if err := alice.AddVariable(ctx, Env("a"), "", "KEY", "v1"); err != nil {
		t.Fatal(err)
	}
	if err := alice.SwitchEnvironment(ctx, "default"); err != nil {
		t.Fatal(err)
	}
	if _, err := carol.ListVariables(ctx, "a", ""); err != nil {
		t.Fatal(err)
	}
	return alice, carol, storage.StateScope(mustWorkspace(t, alice), resourceOf(t, alice, "a"))
}

func hookListing(t *testing.T, a *App, scope string, at int32, race func()) *atomic.Int32 {
	t.Helper()
	var calls atomic.Int32
	a.Runtime.OpenStorage = func(s string) (storage.Store, error) {
		u, err := url.Parse(s)
		if err != nil {
			return nil, err
		}
		store, err := openLocalStorage(u)
		return listingHook{Store: store, scope: scope, calls: &calls, at: at, before: race}, err
	}
	return &calls
}

// A call that found an environment by its name before a deletion landed
// answers as if it came after it: a read does not show the tombstone, which a
// purge cleared, as an empty environment, and a write does not write into it.
func TestACallRacingADeletionFindsNoEnvironment(t *testing.T) {
	t.Parallel()
	for _, purge := range []bool{false, true} {
		for at := int32(2); at <= 4; at++ {
			t.Run(fmt.Sprintf("purge-%t/listing-%d", purge, at), func(t *testing.T) {
				t.Parallel()
				ctx := context.Background()
				for _, write := range []bool{false, true} {
					alice, carol, scope := raceSetup(t)
					calls := hookListing(t, carol, scope, at, func() {
						if _, err := alice.DeleteEnvironment(ctx, "a", purge); err != nil {
							t.Error(err)
						}
					})
					var got map[string]string
					var err error
					if write {
						err = carol.AddVariable(ctx, Env("a"), "", "MORE", "v2")
					} else {
						got, err = carol.ListVariables(ctx, "a", "")
					}
					if calls.Load() < at {
						continue
					}
					// A write may land before the deletion; a read finds the
					// values or nothing, never an empty environment.
					if !apperr.Is(err, apperr.CodeEnvironmentMissing) && (!write || err != nil) {
						t.Fatalf("write %t: got %v, %v; want environment_not_found", write, got, err)
					}
				}
			})
		}
	}
}

// publishHook runs before and after the first publish of a revision in scope.
type publishHook struct {
	storage.Store
	scope         string
	once          *sync.Once
	before, after func()
}

func (h publishHook) Publish(ctx context.Context, o storage.Object) error {
	if o.Kind != storage.KindState || o.Scope != h.scope {
		return h.Store.Publish(ctx, o)
	}
	first := false
	h.once.Do(func() { first = true })
	if first && h.before != nil {
		h.before()
	}
	err := h.Store.Publish(ctx, o)
	if first && h.after != nil {
		h.after()
	}
	return err
}

func hookPublish(t *testing.T, a *App, scope string, before, after func()) {
	t.Helper()
	once := new(sync.Once)
	a.Runtime.OpenStorage = func(s string) (storage.Store, error) {
		u, err := url.Parse(s)
		if err != nil {
			return nil, err
		}
		store, err := openLocalStorage(u)
		return publishHook{Store: store, scope: scope, once: once, before: before, after: after}, err
	}
}

// A write that read the environment before a purge published its tombstone
// and publishes right after it leaves two heads, which the compaction cannot
// take as one: the purge lays the tombstone over both and compacts again
// instead of stopping with purge_incomplete.
func TestAPurgeRacingAWriteCompletes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	alice, carol, scope := raceSetup(t)
	ready, proceed, published := make(chan struct{}), make(chan struct{}), make(chan struct{})
	hookPublish(t, carol, scope, func() {
		close(ready)
		<-proceed
	}, func() { close(published) })
	hookPublish(t, alice, scope, nil, func() {
		close(proceed)
		<-published
	})
	wrote := make(chan error, 1)
	go func() { wrote <- carol.AddVariable(ctx, Env("a"), "", "MORE", "v2") }()
	<-ready
	if _, err := alice.DeleteEnvironment(ctx, "a", true); err != nil {
		t.Fatalf("purge: %v", err)
	}
	// The write's revision landed beside the tombstone, which took it in.
	if err := <-wrote; err != nil && !apperr.Is(err, apperr.CodeEnvironmentMissing) {
		t.Fatalf("write: %v", err)
	}
	if _, err := carol.ListVariables(ctx, "a", ""); !apperr.Is(err, apperr.CodeEnvironmentMissing) {
		t.Fatalf("after the purge carol reads %v", err)
	}
}

// A purge lays its cleared tombstone over conflicts, which it settles by
// deleting everything, instead of asking a person to resolve values about to
// be deleted.
func TestAPurgeSettlesConflicts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	alice, carol, _ := raceSetup(t)
	cfg, err := alice.loadProject()
	if err != nil {
		t.Fatal(err)
	}
	if alice.Storage, err = alice.openStorage(cfg); err != nil {
		t.Fatal(err)
	}
	raceOnPublish(alice, func() {
		if err := carol.EditVariable(ctx, Env("a"), "", "KEY", "carol"); err != nil {
			t.Error(err)
		}
	})
	if err := alice.EditVariable(ctx, Env("a"), "", "KEY", "alice"); err != nil {
		t.Fatal(err)
	}
	alice.Storage = nil
	if set, err := alice.ListConflicts(ctx, "a"); err != nil || len(set.Conflicts) != 1 {
		t.Fatalf("conflicts = %+v, %v", set, err)
	}
	if _, err := alice.DeleteEnvironment(ctx, "a", true); err != nil {
		t.Fatal(err)
	}
	if _, err := carol.ListVariables(ctx, "a", ""); !apperr.Is(err, apperr.CodeEnvironmentMissing) {
		t.Fatalf("reading the purged environment: %v", err)
	}
}

// A read that found an environment by its name before a rename landed
// answers as if it came after it: it never shows what was written under the
// new name as the old one's content.
func TestAReadRacingARenameFindsNoEnvironment(t *testing.T) {
	t.Parallel()
	for at := int32(2); at <= 4; at++ {
		t.Run(fmt.Sprintf("listing-%d", at), func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			alice, carol, scope := raceSetup(t)
			calls := hookListing(t, carol, scope, at, func() {
				if err := alice.RenameEnvironment(ctx, "a", "b"); err != nil {
					t.Error(err)
				}
				if err := alice.AddVariable(ctx, Env("b"), "", "MORE", "v2"); err != nil {
					t.Error(err)
				}
			})
			got, err := carol.ListVariables(ctx, "a", "")
			if calls.Load() < at {
				return
			}
			if err == nil && got["MORE"] != "" {
				t.Fatalf("reading a after it was renamed: %v", got)
			}
			if err != nil && !apperr.Is(err, apperr.CodeEnvironmentMissing) {
				t.Fatal(err)
			}
		})
	}
}
