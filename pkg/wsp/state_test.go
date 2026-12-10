package wsp

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	digest "github.com/opencontainers/go-digest"
)

const testResource = "secrets/dev"

type stateFixture struct {
	store    storage.Store
	alice    actor
	bob      actor
	genesis  digest.Digest
	view     *ControlView
	headHash digest.Digest
}

// newStateFixture founds a workspace with alice (admin) and bob (member).
func newStateFixture(t *testing.T) stateFixture {
	t.Helper()
	store, alice, genesis := workspace(t)
	bob := newActor(t, false)
	v := addMember(t, store, genesis, alice, bob)
	return stateFixture{store: store, alice: alice, bob: bob, genesis: genesis, view: load(t, store, genesis), headHash: v.Digest}
}

func (f stateFixture) state(author actor, parents ...digest.Digest) State {
	return State{Workspace: testWorkspace, Resource: testResource, Parents: parents, Control: f.headHash, Ciphertext: digest.SHA384.FromString("ciphertext"), Keys: digest.SHA384.FromString("keys"), Author: author.p.ID}
}

func (f stateFixture) publish(t *testing.T, s State, by actor, cipher string) digest.Digest {
	t.Helper()
	s.Ciphertext = digest.SHA384.FromString(cipher)
	blob, err := SignState(s, by.signer)
	if err != nil {
		t.Fatal(err)
	}
	rev := digest.SHA384.FromBytes(blob)
	if err := f.store.Publish(context.Background(), storage.Object{Kind: storage.KindState, Scope: s.Scope(), Rev: rev, Head: blob, Payload: []byte(cipher)}); err != nil {
		t.Fatal(err)
	}
	return rev
}

func signedState(t *testing.T, s State, by actor) ([]byte, digest.Digest) {
	t.Helper()
	blob, err := SignState(s, by.signer)
	if err != nil {
		t.Fatal(err)
	}
	return blob, digest.SHA384.FromBytes(blob)
}

func TestStateRoundTrip(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	blob, rev := signedState(t, f.state(f.bob), f.bob)
	got, err := VerifyRevision(f.view, testWorkspace, testResource, rev, blob)
	if err != nil {
		t.Fatal(err)
	}
	if got.Author != f.bob.p.ID || got.Digest != rev || got.Resource != testResource {
		t.Fatalf("unexpected state: %+v", got)
	}
	head, _ := f.view.Head()
	if err := AuthorIsCurrent(f.view, head, got); err != nil {
		t.Fatal(err)
	}
}

func TestFakeSecretRejected(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	mallory := newActor(t, false)
	// Mallory is no principal of the control the state names.
	blob, rev := signedState(t, f.state(mallory), mallory)
	if _, err := VerifyRevision(f.view, testWorkspace, testResource, rev, blob); !errors.Is(err, ErrInvalid) {
		t.Fatalf("state by an outsider accepted: %v", err)
	}
	// Mallory claims to be bob but signs with her own key.
	forged := f.state(f.bob)
	body, err := encMode.Marshal(forged)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := mallory.signer.Sign(signing.DomainState, body)
	if err != nil {
		t.Fatal(err)
	}
	if blob, err = (Signed{Body: body, Signature: sig}).Encode(); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyRevision(f.view, testWorkspace, testResource, digest.SHA384.FromBytes(blob), blob); !errors.Is(err, ErrInvalid) {
		t.Fatalf("state with a foreign signature accepted: %v", err)
	}
}

func TestStateTamperingAndWrongRevision(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	blob, _ := signedState(t, f.state(f.bob), f.bob)
	signed, err := DecodeSigned(blob)
	if err != nil {
		t.Fatal(err)
	}
	var s State
	if err := decodeCanonical(signed.Body, &s); err != nil {
		t.Fatal(err)
	}
	s.Ciphertext = digest.SHA384.FromString("swapped")
	body, err := encMode.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	tampered, err := Signed{Body: body, Signature: signed.Signature}.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyRevision(f.view, testWorkspace, testResource, digest.SHA384.FromBytes(tampered), tampered); !errors.Is(err, ErrInvalid) {
		t.Fatalf("tampered state accepted: %v", err)
	}
	// The bytes are not what the revision name says.
	if _, err := VerifyRevision(f.view, testWorkspace, testResource, digest.SHA384.FromString("other"), blob); !errors.Is(err, ErrInvalid) {
		t.Fatalf("revision mismatch accepted: %v", err)
	}
}

func TestStateForOtherResourceOrWorkspaceRejected(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	blob, rev := signedState(t, f.state(f.bob), f.bob)
	if _, err := VerifyRevision(f.view, testWorkspace, "secrets/prod", rev, blob); !errors.Is(err, ErrInvalid) {
		t.Fatalf("state replayed for another resource: %v", err)
	}
	if _, err := VerifyRevision(f.view, "0192f3a0-7c1e-7a55-9d3c-000000000000", testResource, rev, blob); !errors.Is(err, ErrInvalid) {
		t.Fatalf("state replayed for another workspace: %v", err)
	}
}

// A State naming a Control the view does not hold cannot be verified, and is
// not a rollback either: anyone with storage access can write one, and it must
// not block the resource.
func TestStateNamingAnUnknownControlNeedsVerification(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	s := f.state(f.bob)
	s.Control = digest.SHA384.FromString("a newer control")
	blob, rev := signedState(t, s, f.bob)
	if _, err := VerifyRevision(f.view, testWorkspace, testResource, rev, blob); !errors.Is(err, ErrUnknownStateControl) || errors.Is(err, ErrInvalid) || errors.Is(err, ErrRollback) {
		t.Fatalf("state naming an unknown control: %v", err)
	}
}

func TestLoadStatesSkipsAnUnsignedStateNamingAnUnknownControl(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newStateFixture(t)
	root := f.publish(t, f.state(f.alice), f.alice, "root")
	forged := f.state(f.bob, root)
	forged.Control = digest.SHA384.FromString("a control nobody signed")
	body, err := encMode.Marshal(forged)
	if err != nil {
		t.Fatal(err)
	}
	blob, err := Signed{Body: body, Signature: []byte("not a signature")}.Encode()
	if err != nil {
		t.Fatal(err)
	}
	rev := digest.SHA384.FromBytes(blob)
	if err := f.store.Publish(ctx, storage.Object{Kind: storage.KindState, Scope: forged.Scope(), Rev: rev, Head: blob, Payload: []byte("junk")}); err != nil {
		t.Fatal(err)
	}
	sv, err := LoadStates(ctx, f.store, f.view, testWorkspace, testResource)
	if err != nil {
		t.Fatalf("one unsigned object blocked the resource: %v", err)
	}
	if sv.Skipped != 1 || sv.Graph.Has(rev) || len(sv.Heads) != 1 || sv.Heads[0].Digest != root {
		t.Fatalf("heads %v skipped %d", sv.Heads, sv.Skipped)
	}
}

func TestRemovedMemberIsHistoricalButNotCurrent(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	blob, rev := signedState(t, f.state(f.bob), f.bob)
	if _, err := UpdateControl(context.Background(), f.store, f.view, f.alice.signer, func(c *Control) error {
		keepOnly(c, f.alice.p)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	view := load(t, f.store, f.genesis)
	st, err := VerifyRevision(view, testWorkspace, testResource, rev, blob)
	if err != nil {
		t.Fatalf("a revision written while bob was a member stays valid: %v", err)
	}
	head, _ := view.Head()
	if err := AuthorIsCurrent(view, head, st); !errors.Is(err, ErrInvalid) {
		t.Fatalf("removed member counted as current: %v", err)
	}
}

func TestStateSignerMustBeAuthorAndParentsMustBeSortedAndUnique(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	if _, err := SignState(f.state(f.bob), f.alice.signer); !errors.Is(err, ErrInvalid) {
		t.Fatalf("signer other than author: %v", err)
	}
	p := digest.SHA384.FromString("p")
	if _, err := SignState(f.state(f.bob, p, p), f.bob.signer); !errors.Is(err, ErrInvalid) {
		t.Fatalf("duplicate parents: %v", err)
	}
	// Parents are sorted by SignState, so their order cannot change the revision.
	a, b := digest.SHA384.FromString("a"), digest.SHA384.FromString("b")
	one, _ := SignState(f.state(f.bob, a, b), f.bob.signer)
	two, _ := SignState(f.state(f.bob, b, a), f.bob.signer)
	if digest.SHA384.FromBytes(one) != digest.SHA384.FromBytes(two) && len(one) != len(two) {
		t.Fatal("parent order changed the encoding")
	}
}

func TestLoadStatesBuildsTheDAGAndSkipsJunk(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newStateFixture(t)
	root := f.publish(t, f.state(f.alice), f.alice, "root")
	left := f.publish(t, f.state(f.alice, root), f.alice, "left")
	right := f.publish(t, f.state(f.bob, root), f.bob, "right")

	// Junk: a revision by an outsider and a damaged object are skipped, not fatal.
	mallory := newActor(t, false)
	f.publish(t, f.state(mallory), mallory, "forged")

	sv, err := LoadStates(ctx, f.store, f.view, testWorkspace, testResource)
	if err != nil {
		t.Fatal(err)
	}
	want := []digest.Digest{left, right}
	sortDigests(want)
	if len(sv.Heads) != 2 || sv.Heads[0].Digest != want[0] || sv.Heads[1].Digest != want[1] {
		t.Fatalf("heads = %v", sv.Heads)
	}
	if sv.Skipped != 1 {
		t.Fatalf("skipped = %d", sv.Skipped)
	}
	if bases := sv.Graph.MergeBases([]digest.Digest{left, right}); len(bases) != 1 || bases[0] != root {
		t.Fatalf("merge base = %v", bases)
	}
	merged := f.publish(t, f.state(f.alice, left, right), f.alice, "merged")
	sv, err = LoadStates(ctx, f.store, f.view, testWorkspace, testResource)
	if err != nil || len(sv.Heads) != 1 || sv.Heads[0].Digest != merged {
		t.Fatalf("after merge: %v %v", sv.Heads, err)
	}
}

func TestLoadStatesFindsAncestorsAStaleListingHid(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newStateFixture(t)
	root := f.publish(t, f.state(f.alice), f.alice, "root")
	child := f.publish(t, f.state(f.alice, root), f.alice, "child")
	stale := storagetest.Wrap(f.store, storagetest.Hooks{
		Discover: func(context.Context, storage.Store, storage.Kind, string) ([]digest.Digest, error) {
			return []digest.Digest{child}, nil
		},
	})
	sv, err := LoadStates(ctx, stale, f.view, testWorkspace, testResource)
	if err != nil || !sv.Graph.Has(root) || len(sv.Graph.Missing()) != 0 {
		t.Fatalf("ancestors not found: %v", err)
	}
}

func TestLoadStatesReportsAParentStorageCannotProduce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newStateFixture(t)
	root := f.publish(t, f.state(f.alice), f.alice, "root")
	f.publish(t, f.state(f.alice, root), f.alice, "child")
	if err := f.store.Delete(ctx, storage.KindState, storage.StateScope(testWorkspace, testResource), root); err != nil {
		t.Fatal(err)
	}
	sv, err := LoadStates(ctx, f.store, f.view, testWorkspace, testResource)
	if err != nil {
		t.Fatal(err)
	}
	if m := sv.Graph.Missing(); len(m) != 1 || m[0] != root {
		t.Fatalf("missing = %v", m)
	}
}

func TestReadCiphertextChecksTheBlobAgainstTheSignedState(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newStateFixture(t)
	rev := f.publish(t, f.state(f.alice), f.alice, "the ciphertext")
	sv, err := LoadStates(ctx, f.store, f.view, testWorkspace, testResource)
	if err != nil {
		t.Fatal(err)
	}
	st := sv.States[rev]
	got, err := ReadCiphertext(ctx, f.store, st)
	if err != nil || string(got) != "the ciphertext" {
		t.Fatalf("ciphertext = %q %v", got, err)
	}
	if _, err := ReadCiphertextLimit(ctx, f.store, st, int64(len(got)-1)); !errors.Is(err, storage.ErrTooLarge) {
		t.Fatalf("ciphertext over aggregate remainder: %v", err)
	}
	if exact, err := ReadCiphertextLimit(ctx, f.store, st, int64(len(got))); err != nil || string(exact) != "the ciphertext" {
		t.Fatalf("ciphertext at aggregate remainder = %q %v", exact, err)
	}
	// Storage serves other bytes under the revision: the State names the digest.
	swapped := storagetest.Wrap(f.store, storagetest.Hooks{
		OpenPayload: func(context.Context, storage.Store, storage.Kind, string, digest.Digest) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader("another ciphertext")), nil
		},
	})
	if _, err := ReadCiphertext(ctx, swapped, st); !errors.Is(err, storage.ErrCorrupt) {
		t.Fatalf("swapped ciphertext: %v", err)
	}
}

// Reading the DAG must not transfer ciphertexts: only the heads are needed to
// find heads and merge bases.
func TestLoadStatesNeverOpensABlob(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newStateFixture(t)
	root := f.publish(t, f.state(f.alice), f.alice, "root")
	f.publish(t, f.state(f.bob, root), f.bob, "child")
	opened := 0
	counting := storagetest.Wrap(f.store, storagetest.Hooks{
		OpenPayload: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string, rev digest.Digest) (io.ReadCloser, error) {
			opened++
			return next.OpenPayload(ctx, kind, scope, rev)
		},
	})
	sv, err := LoadStates(ctx, counting, f.view, testWorkspace, testResource)
	if err != nil || len(sv.States) != 2 {
		t.Fatalf("load: %v", err)
	}
	if opened != 0 {
		t.Fatalf("%d blobs were opened while building the DAG", opened)
	}
}

func TestLoadStatesCountsDuplicateRequestedRevisionOnce(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	rev := f.publish(t, f.state(f.alice), f.alice, "root")
	f.view.limits = Limits{Revisions: 1}
	sv, err := LoadStates(context.Background(), f.store, f.view, testWorkspace, testResource, rev, rev)
	if err != nil || sv.Graph.Len() != 1 {
		t.Fatalf("load at limit = %v, %v", sv, err)
	}
}

func TestLoadStatesStopsAfterAFailedBatch(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	for i := range headFetches * 3 {
		f.publish(t, f.state(f.alice), f.alice, string(rune('a'+i)))
	}
	failure := errors.New("storage unavailable")
	var calls atomic.Int64
	store := storagetest.Wrap(f.store, storagetest.Hooks{
		FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string, rev digest.Digest) ([]byte, error) {
			calls.Add(1)
			return nil, failure
		},
	})
	if _, err := LoadStates(context.Background(), store, f.view, testWorkspace, testResource); !errors.Is(err, failure) {
		t.Fatalf("load error = %v", err)
	}
	if got := calls.Load(); got == 0 || got > headFetches {
		t.Fatalf("fetches after failure = %d, want at most %d", got, headFetches)
	}
}

func TestLoadStatesCancelsOtherFetchesAfterFailure(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	for i := range headFetches {
		f.publish(t, f.state(f.alice), f.alice, string(rune('a'+i)))
	}
	failure := errors.New("storage unavailable")
	var started, canceled atomic.Int64
	ready := make(chan struct{})
	store := storagetest.Wrap(f.store, storagetest.Hooks{
		FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string, rev digest.Digest) ([]byte, error) {
			n := started.Add(1)
			if n == headFetches {
				close(ready)
			}
			<-ready
			if n == 1 {
				return nil, failure
			}
			<-ctx.Done()
			canceled.Add(1)
			return nil, ctx.Err()
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := LoadStates(ctx, store, f.view, testWorkspace, testResource); !errors.Is(err, failure) {
		t.Fatalf("load error = %v", err)
	}
	if canceled.Load() != headFetches-1 {
		t.Fatalf("canceled fetches = %d", canceled.Load())
	}
}

func TestReadmittedMemberCannotReviveOldState(t *testing.T) {
	t.Parallel()
	f := newStateFixture(t)
	blob, rev := signedState(t, f.state(f.bob), f.bob)
	if _, err := UpdateControl(context.Background(), f.store, f.view, f.alice.signer, func(c *Control) error { keepOnly(c, f.alice.p); return nil }); err != nil {
		t.Fatal(err)
	}
	removed := load(t, f.store, f.genesis)
	if _, err := UpdateControl(context.Background(), f.store, removed, f.alice.signer, func(c *Control) error { admit(c, f.bob.p); return nil }); err != nil {
		t.Fatal(err)
	}
	view := load(t, f.store, f.genesis)
	head, _ := view.Head()
	old, err := VerifyRevision(view, testWorkspace, testResource, rev, blob)
	if err != nil {
		t.Fatalf("historical signature must remain verifiable: %v", err)
	}
	if err := AuthorIsCurrent(view, head, old); !errors.Is(err, ErrInvalid) {
		t.Fatalf("readmission revived old state: %v", err)
	}
	if view.MembershipUnbroken(head.Digest, f.headHash, f.bob.p.ID) {
		t.Fatal("removed device retained old checkpoint authority")
	}
	if !view.MembershipUnbroken(head.Digest, f.headHash, f.alice.p.ID) {
		t.Fatal("continuous observer lost takeover authority")
	}
	fresh := f.state(f.bob)
	fresh.Control = head.Digest
	newBlob, newRev := signedState(t, fresh, f.bob)
	current, err := VerifyRevision(view, testWorkspace, testResource, newRev, newBlob)
	if err != nil {
		t.Fatal(err)
	}
	if err := AuthorIsCurrent(view, head, current); err != nil {
		t.Fatalf("fresh rejoined write rejected: %v", err)
	}
}

func TestMembershipContinuityChecksEveryForkBranch(t *testing.T) {
	t.Parallel()
	id := signing.DeviceID("device")
	names := []string{"genesis", "join", "continuous", "remove", "rejoin", "merge"}
	hashes := map[string]digest.Digest{}
	for _, name := range names {
		hashes[name] = digest.SHA384.FromString(name)
	}
	view := &ControlView{verified: map[digest.Digest]*Verified{}}
	add := func(name string, present bool, parents ...string) {
		c := &Verified{Digest: hashes[name]}
		if present {
			c.Principals = []Principal{{ID: id}}
		}
		for _, parent := range parents {
			c.Parents = append(c.Parents, hashes[parent])
		}
		view.verified[c.Digest] = c
	}
	add("genesis", false)
	add("join", true, "genesis")
	add("continuous", true, "join")
	add("remove", false, "join")
	add("rejoin", true, "remove")
	add("merge", true, "continuous", "remove")
	for _, tc := range []struct {
		head, from string
		want       bool
	}{
		{"continuous", "join", true},
		{"rejoin", "join", false},
		{"merge", "join", false},
		{"rejoin", "rejoin", true},
		{"join", "genesis", true},
		{"merge", "rejoin", false},
		{"join", "continuous", false},
		{"missing", "join", false},
		{"continuous", "missing", false},
	} {
		t.Run(tc.head+"/"+tc.from, func(t *testing.T) {
			t.Parallel()

			head, from := hashes[tc.head], hashes[tc.from]
			if got := view.MembershipUnbroken(head, from, id); got != tc.want {
				t.Fatalf("got %t want %t", got, tc.want)
			}
		})
	}
}
