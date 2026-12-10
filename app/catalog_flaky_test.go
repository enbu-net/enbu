package app

import (
	"context"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

var errFlakyNetwork = errors.New("connection reset")

// flakyReads makes the nth fetch of a head in scope fail with fail, or with
// payload set, the nth payload read.
func flakyReads(a *App, scope string, payload bool, nth int32, fail error) {
	var calls atomic.Int32
	failing := func(kind storage.Kind, s string) bool {
		return kind == storage.KindState && s == scope && calls.Add(1) == nth
	}
	a.Storage = storagetest.Wrap(a.Storage, storagetest.Hooks{
		FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, s string, rev digest.Digest) ([]byte, error) {
			if !payload && failing(kind, s) {
				return nil, fail
			}
			return next.FetchHead(ctx, kind, s, rev)
		},
		OpenPayload: func(ctx context.Context, next storage.Store, kind storage.Kind, s string, rev digest.Digest) (io.ReadCloser, error) {
			if payload && failing(kind, s) {
				return nil, fail
			}
			return next.OpenPayload(ctx, kind, s, rev)
		},
	})
}

func listNames(t *testing.T, a *App) ([]string, error) {
	t.Helper()
	envs, err := a.ListEnvironments(bg)
	names := make([]string, 0, len(envs))
	for _, e := range envs {
		names = append(names, e.Name)
	}
	return names, err
}

// A device that has not read an environment yet and fails to reach storage
// while listing reports the failure, rather than an environment that does
// not exist.
func TestAnEnvironmentStorageFailsToShowIsNotMissing(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		payload bool
		fail    error
	}{
		{"head network", false, errFlakyNetwork}, {"payload network", true, errFlakyNetwork},
		{"head missing once", false, storage.ErrNotFound}, {"head damaged once", false, storage.ErrCorrupt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			alice := newAlice(t)
			bob := approved(t, alice)
			if err := alice.CreateEnvironment(bg, "staging"); err != nil {
				t.Fatal(err)
			}
			flakyReads(bob, storage.StateScope(mustWorkspace(t, alice), resourceOf(t, alice, "staging")), tc.payload, 1, tc.fail)
			names, err := listNames(t, bob)
			if err != nil && errors.Is(tc.fail, errFlakyNetwork) {
				// Failing is fine; asking again shows it.
				names, err = listNames(t, bob)
			}
			if err != nil || !slices.Contains(names, "staging") {
				t.Fatalf("environments: %v %v", names, err)
			}
			if _, err := bob.ListVariables(bg, "staging", ""); apperr.Is(err, apperr.CodeEnvironmentMissing) {
				t.Fatal(err)
			}
		})
	}
}

// A device that read an environment before keeps it listed under the name
// it read when storage hides it, but a failure to reach storage is no
// hiding: a rename it has not seen yet must not leave the environment under
// its old name.
func TestAStorageFailureDoesNotListARenamedEnvironmentUnderItsOldName(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	if err := alice.CreateEnvironment(bg, "staging"); err != nil {
		t.Fatal(err)
	}
	if err := alice.AddVariable(bg, Env("staging"), "", "KEY", "v"); err != nil {
		t.Fatal(err)
	}
	if _, err := bob.ListVariables(bg, "staging", ""); err != nil {
		t.Fatal(err)
	}
	if err := alice.RenameEnvironment(bg, "staging", "prod"); err != nil {
		t.Fatal(err)
	}
	flakyReads(bob, storage.StateScope(mustWorkspace(t, alice), resourceOf(t, alice, "prod")), true, 1, errFlakyNetwork)
	names, err := listNames(t, bob)
	if err == nil && !slices.Contains(names, "prod") {
		t.Fatalf("listing while storage fails: %v", names)
	}
	if names, err = listNames(t, bob); err != nil || !slices.Contains(names, "prod") {
		t.Fatalf("environments: %v %v", names, err)
	}
}

// What anyone able to write to storage leaves there, undecodable or
// oversized, is passed over: it never stops the listing.
func TestJunkInStorageDoesNotStopTheListing(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	ws := mustWorkspace(t, alice)
	for i, head := range []string{"junk", strings.Repeat("x", 1<<20), "{\"workspace\":\"" + ws + "\"}"} {
		scope := storage.StateScope(ws, environment.ResourcePrefix+"junk"+strconv.Itoa(i))
		if err := alice.Storage.Publish(bg, storagetest.Object(storage.KindState, scope, head, "cipher")); err != nil {
			t.Fatal(err)
		}
	}
	for _, a := range []*App{alice, bob} {
		if names, err := listNames(t, a); err != nil || !slices.Equal(names, []string{"default"}) {
			t.Fatalf("environments: %v %v", names, err)
		}
	}
}
