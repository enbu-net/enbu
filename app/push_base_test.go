package app

import (
	"context"
	"errors"
	"io"
	"testing"

	agecrypto "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

var errPayloadOffline = errors.New("payload offline")

// recordingStore remembers the States published through it.
type recordingStore struct {
	storage.Store
	states map[digest.Digest]bool
}

func (s *recordingStore) Publish(ctx context.Context, o storage.Object) error {
	if o.Kind == storage.KindState {
		s.states[o.Rev] = true
	}
	return s.Store.Publish(ctx, o)
}

// staleOfflineStore fails to read the ciphertext of every State but the
// recorded ones.
type staleOfflineStore struct {
	storage.Store
	reachable map[digest.Digest]bool
}

func (s staleOfflineStore) OpenPayload(ctx context.Context, kind storage.Kind, scope string, rev digest.Digest) (io.ReadCloser, error) {
	if kind == storage.KindState && !s.reachable[rev] {
		return nil, errPayloadOffline
	}
	return s.Store.OpenPayload(ctx, kind, scope, rev)
}

// A base revision that cannot be read for any reason but its key or its
// ciphertext being gone fails the diff and the push, instead of reading as a
// file without a base.
func TestFileBaseReturnsStorageFailures(t *testing.T) {
	t.Parallel()
	alice, bob := pushPair(t)
	writeHere(t, alice, ".env", "KEY=one\n")
	if _, err := alice.PushFiles(bg, Env("default"), PushOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := bob.PullToFolder(bg, "default", PullOptions{ConfirmAll: true}); err != nil {
		t.Fatal(err)
	}
	recorder := &recordingStore{Store: alice.Storage, states: map[digest.Digest]bool{}}
	alice.Storage = recorder
	writeHere(t, alice, ".env", "KEY=two\n")
	if _, err := alice.PushFiles(bg, Env("default"), PushOptions{}); err != nil {
		t.Fatal(err)
	}
	writeHere(t, bob, ".env", "KEY=one\nOTHER=bob\n")
	bob.Storage = staleOfflineStore{Store: bob.Storage, reachable: recorder.states}
	if _, err := bob.DiffFiles(bg, "default", nil); !errors.Is(err, errPayloadOffline) {
		t.Fatalf("diff error = %v, want the storage failure", err)
	}
	if _, err := bob.PushFiles(bg, Env("default"), PushOptions{}); !errors.Is(err, errPayloadOffline) {
		t.Fatalf("push error = %v, want the storage failure", err)
	}
}

func TestUnopenableIsOnlyAMissingKeyOrCiphertext(t *testing.T) {
	t.Parallel()
	for err, want := range map[error]bool{
		ciphertextGoneError{}:             true,
		&agecrypto.NoIdentityMatchError{}: true,
		errPayloadOffline:                 false,
		context.Canceled:                  false,
	} {
		if got := unopenable(err); got != want {
			t.Errorf("unopenable(%v) = %v, want %v", err, got, want)
		}
	}
}
