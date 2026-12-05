package wsp

import (
	"context"
	"errors"
	"slices"
	"sync"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

// headFetches bounds how many heads LoadStates fetches at once.
const headFetches = 8

type fetchedHead struct {
	head []byte
	err  error
}

type serialHeadReadsKey struct{}

// HeadOrder answers, for n heads a batch fetches, the order to fetch them in:
// a permutation of 0..n-1.
type HeadOrder func(n int) []int

// WithSerialHeadReads disables speculative parallel fetches for a caller that
// schedules external effects itself. Verification and error handling are identical.
func WithSerialHeadReads(ctx context.Context) context.Context {
	return WithHeadOrder(ctx, nil)
}

// WithHeadOrder is WithSerialHeadReads fetching each batch in the sequence
// that order picks (nil: as listed). The parallel fetch completes heads in
// any order and stops at whichever terminal failure comes first; a
// deterministic simulation passes a seeded order so its serial fetch explores
// those outcomes too.
func WithHeadOrder(ctx context.Context, order HeadOrder) context.Context {
	if order == nil {
		order = listedOrder
	}
	return context.WithValue(ctx, serialHeadReadsKey{}, order)
}

func listedOrder(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

func terminalHeadError(err error) bool {
	return err != nil && !errors.Is(err, storage.ErrNotFound) && !errors.Is(err, storage.ErrCorrupt)
}

// fetchHead fetches a listed head, asking once more when storage answers that
// it is missing or damaged: a listed object carries no authority while it
// cannot be read, so one failed answer would otherwise decide what this
// operation trusts (an earlier Control, an older revision) or report a
// rollback. An object that stays unreadable is skipped as before.
func fetchHead(ctx context.Context, store storage.Store, kind storage.Kind, scope string, rev digest.Digest) ([]byte, error) {
	head, err := store.FetchHead(ctx, kind, scope, rev)
	if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrCorrupt) {
		head, err = store.FetchHead(ctx, kind, scope, rev)
	}
	return head, err
}

// prefetchHeads fetches one bounded batch. Terminal failures cancel the other
// requests; the caller verifies and releases this batch before fetching more.
func prefetchHeads(ctx context.Context, store storage.Store, scope string, revs []digest.Digest) (map[digest.Digest]fetchedHead, error) {
	return prefetchKindHeads(ctx, store, storage.KindState, scope, revs)
}

// prefetchKindHeads is prefetchHeads for any kind of object.
func prefetchKindHeads(ctx context.Context, store storage.Store, kind storage.Kind, scope string, revs []digest.Digest) (map[digest.Digest]fetchedHead, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	out := make(map[digest.Digest]fetchedHead, len(revs))
	if order, _ := ctx.Value(serialHeadReadsKey{}).(HeadOrder); order != nil {
		for _, i := range order(len(revs)) {
			rev := revs[i]
			head, err := fetchHead(ctx, store, kind, scope, rev)
			out[rev] = fetchedHead{head, err}
			if terminalHeadError(err) {
				return nil, err
			}
		}
		return out, ctx.Err()
	}

	var mu sync.Mutex
	var wg sync.WaitGroup
	var failure error
	for _, rev := range revs {
		if ctx.Err() != nil {
			break
		}
		wg.Go(func() {
			head, err := fetchHead(ctx, store, kind, scope, rev)
			mu.Lock()
			defer mu.Unlock()
			out[rev] = fetchedHead{head, err}
			if terminalHeadError(err) && failure == nil {
				failure = err
				cancel()
			}
		})
	}
	wg.Wait()
	if failure != nil {
		return nil, failure
	}
	return out, ctx.Err()
}

// headBatches fetches the heads of a list a batch at a time, in parallel
// within a batch: a new device reads the heads of every Control and key
// bundle once, thousands of them in a large team, and one at a time that
// would take minutes on a registry. Only one batch is held at once.
type headBatches struct {
	store   storage.Store
	kind    storage.Kind
	scope   string
	pending []digest.Digest // listed, not fetched yet, in order
	fetched map[digest.Digest]fetchedHead
}

func newHeadBatches(store storage.Store, kind storage.Kind, scope string, revs []digest.Digest) *headBatches {
	return &headBatches{store: store, kind: kind, scope: scope, pending: slices.Clone(revs), fetched: map[digest.Digest]fetchedHead{}}
}

// fetch returns the head of rev, fetching it with the next listed revisions
// when it is not fetched yet: at most limit heads in all, none that skip
// reports as already read, so a budget on reads still holds.
func (b *headBatches) fetch(ctx context.Context, rev digest.Digest, limit int, skip func(digest.Digest) bool) ([]byte, error) {
	if h, ok := b.fetched[rev]; ok {
		delete(b.fetched, rev)
		return h.head, h.err
	}
	batch := []digest.Digest{rev}
	for len(b.pending) > 0 && len(batch) < min(headFetches, limit) {
		next := b.pending[0]
		b.pending = b.pending[1:]
		if next != rev && !slices.Contains(batch, next) && (skip == nil || !skip(next)) {
			batch = append(batch, next)
		}
	}
	got, err := prefetchKindHeads(ctx, b.store, b.kind, b.scope, batch)
	if err != nil {
		return nil, err
	}
	for d, h := range got {
		if d != rev {
			b.fetched[d] = h
		}
	}
	return got[rev].head, got[rev].err
}
