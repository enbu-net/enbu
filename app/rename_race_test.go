//go:build fixture

package app

import (
	"context"
	"fmt"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

// listingHook runs before just before the at-th listing of the revisions in
// scope.
type listingHook struct {
	storage.Store
	scope  string
	calls  *atomic.Int32
	at     int32
	before func()
}

func (h listingHook) Discover(ctx context.Context, kind storage.Kind, scope string) ([]digest.Digest, error) {
	if kind == storage.KindState && scope == h.scope && h.calls.Add(1) == h.at {
		h.before()
	}
	return h.Store.Discover(ctx, kind, scope)
}

// A write to an environment's .env file that lands after a concurrent rename
// edits the renamed file: the variable stays visible under the new name, and
// no stray file under the old name keeps the environment from being renamed
// back.
func TestAWriteRacingARenameEditsTheRenamedFile(t *testing.T) {
	t.Parallel()
	// The first listing finds the environment by its name.
	for at := int32(2); at <= 4; at++ {
		t.Run(fmt.Sprintf("listing-%d", at), func(t *testing.T) {
			t.Parallel()
			renameDuringWrite(t, at)
		})
	}
}

func renameDuringWrite(t *testing.T, at int32) {
	t.Helper()
	ctx := context.Background()
	raw := localStorageURL(t)
	alice, carol := movingTeam(t, raw)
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
	var calls atomic.Int32
	scope := storage.StateScope(mustWorkspace(t, alice), resourceOf(t, alice, "a"))
	carol.Runtime.OpenStorage = func(s string) (storage.Store, error) {
		u, err := url.Parse(s)
		if err != nil {
			return nil, err
		}
		store, err := openLocalStorage(u)
		return listingHook{Store: store, scope: scope, calls: &calls, at: at, before: func() {
			if err := alice.RenameEnvironment(ctx, "a", "b"); err != nil {
				t.Error(err)
			}
		}}, err
	}
	if err := carol.AddVariable(ctx, Env("a"), "", "MORE", "v2"); err != nil {
		t.Fatal(err)
	}
	if calls.Load() < at {
		t.Skipf("the write listed revisions %d times", calls.Load())
	}
	got, err := alice.ListVariables(ctx, "b", "")
	if err != nil {
		t.Fatal(err)
	}
	if got["KEY"] != "v1" || got["MORE"] != "v2" {
		t.Fatalf("b holds %v", got)
	}
	if err := alice.RenameEnvironment(ctx, "b", "a"); err != nil {
		t.Fatalf("renaming back: %v", err)
	}
	if got, err := alice.ListVariables(ctx, "a", ""); err != nil || got["MORE"] != "v2" {
		t.Fatalf("a holds %v, %v", got, err)
	}
}
