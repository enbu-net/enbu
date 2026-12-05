package storagetest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

// Object builds a valid object whose revision is the digest of head, with the
// given payload ("" for none).
func Object(kind storage.Kind, scope string, head, payload string) storage.Object {
	return storage.Object{Kind: kind, Scope: scope, Rev: digest.SHA384.FromString(head), Head: []byte(head), Payload: []byte(payload)}
}

// Scope returns a valid state scope derived from name.
func Scope(name string) string { return storage.StateScope("workspace", name) }

// Contract checks the behavior every backend must provide.
func Contract(t *testing.T, s storage.Store) {
	t.Helper()
	ctx := context.Background()
	scope, other := Scope("secrets/dev"), Scope("secrets/prod")

	state := Object(storage.KindState, scope, "head-state-1", "ciphertext-1")
	control := Object(storage.KindControl, "", "head-control-1", "")
	request := Object(storage.KindRequest, storage.RequestScope(1_700_000_000), "head-request-1", "")
	newer := Object(storage.KindRequest, storage.RequestScope(1_800_000_000), "head-request-2", "")
	large := Object(storage.KindState, scope, "head-large", strings.Repeat("x", 100000))
	for _, o := range []storage.Object{state, control, request, newer, large} {
		if err := s.Publish(ctx, o); err != nil {
			t.Fatalf("publish %s: %v", o.Kind, err)
		}
		if err := s.Publish(ctx, o); err != nil {
			t.Fatalf("publish %s again must be idempotent: %v", o.Kind, err)
		}
		head, err := s.FetchHead(ctx, o.Kind, o.Scope, o.Rev)
		if err != nil || !bytes.Equal(head, o.Head) {
			t.Fatalf("head of %s: %v", o.Kind, err)
		}
		got, err := storage.ReadPayload(ctx, s, o.Kind, o.Scope, o.Rev, storage.MaxPayloadBytes)
		if len(o.Payload) == 0 {
			if !errors.Is(err, storage.ErrNotFound) {
				t.Fatalf("a payload that is not there: %v", err)
			}
		} else if err != nil || !bytes.Equal(got, o.Payload) {
			t.Fatalf("payload of %s: %v", o.Kind, err)
		}
	}

	// A name holds one content. The same head with another payload is rejected.
	forged := state
	forged.Payload = []byte("other ciphertext")
	if err := s.Publish(ctx, forged); err == nil || !errors.Is(err, storage.ErrCorrupt) {
		t.Fatalf("republishing different content: %v", err)
	}

	// Discover is scoped by kind and scope.
	state2 := Object(storage.KindState, scope, "head-state-2", "ciphertext-2")
	elsewhere := Object(storage.KindState, other, "head-state-3", "ciphertext-3")
	for _, o := range []storage.Object{state2, elsewhere} {
		if err := s.Publish(ctx, o); err != nil {
			t.Fatal(err)
		}
	}
	revs, err := s.Discover(ctx, storage.KindState, scope)
	if err != nil {
		t.Fatal(err)
	}
	if want := sortedRevs(state.Rev, state2.Rev, large.Rev); !equalRevs(revs, want) {
		t.Fatalf("discover state = %v, want %v", revs, want)
	}
	if revs, err := s.Discover(ctx, storage.KindControl, ""); err != nil || !equalRevs(revs, []digest.Digest{control.Rev}) {
		t.Fatalf("discover control = %v %v", revs, err)
	}
	wantRequests := []storage.RequestRef{{Scope: newer.Scope, Rev: newer.Rev}, {Scope: request.Scope, Rev: request.Rev}}
	if refs, err := s.DiscoverRequests(ctx); err != nil || !slices.Equal(refs, wantRequests) {
		t.Fatalf("discover requests = %v %v, want newest first", refs, err)
	}
	if revs, err := s.Discover(ctx, storage.KindState, Scope("secrets/none")); err != nil || len(revs) != 0 {
		t.Fatalf("discover empty scope = %v %v", revs, err)
	}
	compactionScope := Scope("secrets/compaction-only")
	compactionOnly := Object(storage.KindCompaction, compactionScope, "orphaned-compaction", "")
	if err := s.Publish(ctx, compactionOnly); err != nil {
		t.Fatal(err)
	}
	// Scopes includes compaction-only buckets and deduplicates state buckets.
	if scopes, err := s.Scopes(ctx); err != nil || !slices.Equal(scopes, sortedScopes(scope, other, compactionScope)) {
		t.Fatalf("scopes = %v %v, want %v", scopes, err, sortedScopes(scope, other, compactionScope))
	}

	// Missing and invalid references.
	if _, err := s.FetchHead(ctx, storage.KindState, scope, digest.SHA384.FromString("missing")); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if _, err := s.OpenPayload(ctx, storage.KindState, scope, digest.SHA384.FromString("missing")); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("missing payload: %v", err)
	}
	if _, err := s.FetchHead(ctx, storage.KindState, "../escape", state.Rev); err == nil {
		t.Fatal("invalid scope accepted")
	}
	if _, err := s.FetchHead(ctx, storage.KindControl, "", "sha256:xyz"); err == nil {
		t.Fatal("invalid digest accepted")
	}
	bad := state
	bad.Rev = digest.SHA384.FromString("something else")
	if err := s.Publish(ctx, bad); err == nil {
		t.Fatal("object whose revision is not the digest of its head was published")
	}

	// Concurrent writers never overwrite each other.
	var wg sync.WaitGroup
	var objs []storage.Object
	for i := range 8 {
		objs = append(objs, Object(storage.KindState, other, fmt.Sprintf("concurrent-%d", i), "cipher"))
	}
	errs := make([]error, len(objs))
	for i := range objs {
		wg.Go(func() { ; errs[i] = s.Publish(ctx, objs[i]) })
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent publish %d: %v", i, err)
		}
	}
	got, err := s.Discover(ctx, storage.KindState, other)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[digest.Digest]bool{}
	for _, r := range got {
		seen[r] = true
	}
	for _, o := range objs {
		if !seen[o.Rev] {
			t.Fatalf("concurrent revision %s is not discoverable", o.Rev)
		}
	}

	// Delete removes the object, or reports that the backend cannot.
	err = s.Delete(ctx, storage.KindState, scope, state2.Rev)
	switch {
	case errors.Is(err, storage.ErrUnsupported):
		if _, err := s.FetchHead(ctx, storage.KindState, scope, state2.Rev); err != nil {
			t.Fatalf("fetch after an unsupported delete: %v", err)
		}
	case err != nil:
		t.Fatalf("delete: %v", err)
	default:
		if _, err := s.FetchHead(ctx, storage.KindState, scope, state2.Rev); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("fetch after delete: %v", err)
		}
	}

	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.Discover(cctx, storage.KindState, scope); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled discover: %v", err)
	}
}

func sortedScopes(scopes ...string) []string {
	out := slices.Clone(scopes)
	sort.Strings(out)
	return out
}

func sortedRevs(revs ...digest.Digest) []digest.Digest {
	slices.Sort(revs)
	return revs
}

func equalRevs(a, b []digest.Digest) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// RequestNames are n request names, newest first, the first filed at now.
func RequestNames(tb testing.TB, n int) ([]string, []storage.RequestRef) {
	tb.Helper()
	var names []string
	var refs []storage.RequestRef
	for i := range n {
		ref := storage.RequestRef{Scope: storage.RequestScope(int64(2_000_000_000 - i)), Rev: storage.SumString(fmt.Sprintf("request-budget-%d", i))}
		name, err := storage.Name(storage.KindRequest, ref.Scope, ref.Rev)
		if err != nil {
			tb.Fatal(err)
		}
		names, refs = append(names, name), append(refs, ref)
	}
	return names, refs
}
