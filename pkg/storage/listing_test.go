package storage_test

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

var listingScope = storagetest.Scope("secrets/dev")

func (r *fakeRegistry) listings() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lists
}

// plant puts a tag in the registry as another writer would.
func (r *fakeRegistry) plant(t *testing.T, o storage.Object) {
	t.Helper()
	name, err := storage.Name(o.Kind, o.Scope, o.Rev)
	if err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.manifests[name] = []byte("{}")
}

func TestOCIAnswersTheQuestionsOfAnOperationFromOneListing(t *testing.T) {
	t.Parallel()
	r, s := newFakeRegistry(t)
	ctx := context.Background()
	control := storagetest.Object(storage.KindControl, "", "control", "")
	state := storagetest.Object(storage.KindState, listingScope, "state", "payload")
	r.plant(t, control)
	r.plant(t, state)

	if revs, err := s.Discover(ctx, storage.KindControl, ""); err != nil || !slices.Equal(revs, []digest.Digest{control.Rev}) {
		t.Fatalf("controls = %v %v", revs, err)
	}
	if revs, err := s.Discover(ctx, storage.KindState, listingScope); err != nil || !slices.Equal(revs, []digest.Digest{state.Rev}) {
		t.Fatalf("states = %v %v", revs, err)
	}
	if scopes, err := s.Scopes(ctx); err != nil || !slices.Equal(scopes, []string{listingScope}) {
		t.Fatalf("scopes = %v %v", scopes, err)
	}
	if revs, err := s.Discover(ctx, storage.KindKeys, listingScope); err != nil || len(revs) != 0 {
		t.Fatalf("keys = %v %v", revs, err)
	}
	if refs, err := s.DiscoverRequests(ctx); err != nil || len(refs) != 0 {
		t.Fatalf("requests = %v %v", refs, err)
	}
	if got := r.listings(); got != 1 {
		t.Fatalf("five questions listed the registry %d times, want once", got)
	}
}

func TestOCIListsAgainWhenAskedTheSameQuestionTwice(t *testing.T) {
	t.Parallel()
	r, s := newFakeRegistry(t)
	ctx := context.Background()
	first := storagetest.Object(storage.KindState, listingScope, "first", "payload")
	r.plant(t, first)
	if revs, err := s.Discover(ctx, storage.KindState, listingScope); err != nil || len(revs) != 1 {
		t.Fatalf("states = %v %v", revs, err)
	}

	// Another device publishes a revision and its key bundle.
	second := storagetest.Object(storage.KindState, listingScope, "second", "payload")
	keys := storagetest.Object(storage.KindKeys, listingScope, "keys", "payload")
	r.plant(t, second)
	r.plant(t, keys)

	// The check before a write asks again and sees it; what it asks next is
	// answered as of that listing.
	if revs, err := s.Discover(ctx, storage.KindState, listingScope); err != nil || len(revs) != 2 {
		t.Fatalf("states asked again = %v %v", revs, err)
	}
	if revs, err := s.Discover(ctx, storage.KindKeys, listingScope); err != nil || !slices.Equal(revs, []digest.Digest{keys.Rev}) {
		t.Fatalf("keys = %v %v", revs, err)
	}
	if got := r.listings(); got != 2 {
		t.Fatalf("listed the registry %d times, want twice", got)
	}
}

func TestOCISeesItsOwnPublishWithoutListing(t *testing.T) {
	t.Parallel()
	r, s := newFakeRegistry(t)
	ctx := context.Background()
	if scopes, err := s.Scopes(ctx); err != nil || len(scopes) != 0 {
		t.Fatalf("scopes = %v %v", scopes, err)
	}
	o := storagetest.Object(storage.KindState, listingScope, "mine", "payload")
	if err := s.Publish(ctx, o); err != nil {
		t.Fatal(err)
	}
	if revs, err := s.Discover(ctx, storage.KindState, listingScope); err != nil || !slices.Equal(revs, []digest.Digest{o.Rev}) {
		t.Fatalf("states = %v %v", revs, err)
	}
	if got := r.listings(); got != 1 {
		t.Fatalf("listed the registry %d times, want once", got)
	}
}

func TestOCIStartsANewListingForEachOperation(t *testing.T) {
	t.Parallel()
	r, s := newFakeRegistry(t)
	ctx := context.Background()
	if revs, err := s.Discover(ctx, storage.KindControl, ""); err != nil || len(revs) != 0 {
		t.Fatalf("controls = %v %v", revs, err)
	}
	state := storagetest.Object(storage.KindState, listingScope, "state", "payload")
	r.plant(t, state)
	// The same operation may answer as of its listing; the next one may not.
	if revs, err := s.Discover(ctx, storage.KindState, listingScope); err != nil || len(revs) != 0 {
		t.Fatalf("states in the same operation = %v %v", revs, err)
	}
	next := storage.Operation(storage.MapErrors(s, func(err error) error { return err }))
	if revs, err := next.Discover(ctx, storage.KindState, listingScope); err != nil || !slices.Equal(revs, []digest.Digest{state.Rev}) {
		t.Fatalf("states in the next operation = %v %v", revs, err)
	}
}

func TestOCIReadsTheNewestRequestsFromAListingItHas(t *testing.T) {
	t.Parallel()
	r, s := newFakeRegistry(t)
	ctx := context.Background()
	r.mu.Lock()
	for i := range storage.MaxRequestRefs + 1 {
		r.manifests["r-"+storage.RequestScope(int64(i))+"-"+digest.SHA384.FromString(strconv.Itoa(i)).Encoded()] = []byte("{}")
	}
	r.mu.Unlock()
	if _, err := s.Scopes(ctx); err != nil {
		t.Fatal(err)
	}
	refs, err := s.DiscoverRequests(ctx)
	if err != nil || len(refs) != storage.MaxRequestRefs || refs[0].Scope != storage.RequestScope(storage.MaxRequestRefs) {
		t.Fatalf("requests = %d %v", len(refs), err)
	}
	if got := r.listings(); got != 1 {
		t.Fatalf("listed the registry %d times, want once", got)
	}
}

func TestListing(t *testing.T) {
	t.Parallel()
	var l storage.Listing
	calls := 0
	list := func() ([]string, error) {
		calls++
		return []string{"a", "b"}, nil
	}
	if _, ok := l.Known("q"); ok {
		t.Fatal("a listing never made answered")
	}
	failed := errors.New("offline")
	if _, err := l.Names("q", func() ([]string, error) { return nil, failed }); !errors.Is(err, failed) {
		t.Fatalf("err = %v", err)
	}
	first, err := l.Names("q", list)
	if err != nil || calls != 1 {
		t.Fatalf("names = %v %v after %d listings", first, err, calls)
	}
	l.Published("c")
	l.Published("c")
	l.Deleted("a")
	l.Deleted("absent")
	if !slices.Equal(first, []string{"a", "b"}) {
		t.Fatalf("an answer already given changed: %v", first)
	}
	if _, ok := l.Known("q"); ok {
		t.Fatal("a question asked before was answered without listing")
	}
	if got, ok := l.Known("other"); !ok || !slices.Equal(got, []string{"b", "c"}) {
		t.Fatalf("known = %v %v", got, ok)
	}
	if _, ok := l.Known("other"); ok {
		t.Fatal("the same question was answered twice without listing")
	}
	if _, err := l.Names("q", list); err != nil || calls != 2 {
		t.Fatalf("asked again: %v after %d listings", err, calls)
	}
}
