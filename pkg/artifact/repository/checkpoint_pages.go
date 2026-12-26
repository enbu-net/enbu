package repository

import (
	"context"
	"strings"
	"sync"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
)

// pageWidth bounds what one page lists. Every epoch change rewrites the
// whole tree under the new key, and each page costs a remote store several
// requests, so narrow pages would make a change slower as history grows.
const pageWidth = 256
const pageLimit = 1 << 16

type page[T any] struct {
	_        struct{} `cbor:",toarray"`
	Kind     string
	Level    uint64
	Entries  []T
	Children []artifact.Digest
}

func writePages[T any](ctx context.Context, e *Epoch, s storage.Store, kind storage.Kind, entries []T) (artifact.Digest, error) {
	name := strings.TrimPrefix(string(kind), storage.ArtifactPrefix)
	if len(entries) > pageLimit {
		return artifact.Digest{}, artifact.ErrInvalid
	}
	if len(entries) == 0 {
		return e.put(ctx, s, kind, &page[T]{Kind: name, Entries: []T{}, Children: []artifact.Digest{}})
	}
	links := make([]artifact.Digest, 0, (len(entries)+pageWidth-1)/pageWidth)
	for rest := entries; len(rest) > 0; {
		n, err := leafLength(kind, rest)
		if err != nil {
			return artifact.Digest{}, err
		}
		id, err := e.put(ctx, s, kind, &page[T]{Kind: name, Entries: rest[:n], Children: []artifact.Digest{}})
		if err != nil {
			return artifact.Digest{}, err
		}
		links = append(links, id)
		rest = rest[n:]
	}
	for level := uint64(1); len(links) > 1; level++ {
		next := make([]artifact.Digest, 0, (len(links)+pageWidth-1)/pageWidth)
		for start := 0; start < len(links); start += pageWidth {
			id, err := e.put(ctx, s, kind, &page[T]{Kind: name, Level: level, Entries: []T{}, Children: links[start:min(start+pageWidth, len(links))]})
			if err != nil {
				return artifact.Digest{}, err
			}
			next = append(next, id)
		}
		links = next
	}
	return links[0], nil
}

// leafLength counts the leading entries that fit one leaf: at most pageWidth,
// and no more than storage.MaxHeadBytes encoded, which leaves the rest of the
// kind's limit to the frame around them. A larger entry gets its own leaf.
func leafLength[T any](kind storage.Kind, entries []T) (int, error) {
	size := 0
	for i := range min(pageWidth, len(entries)) {
		raw, err := artifact.EncodeBounded(&entries[i], int(kind.HeadLimit()))
		if err != nil {
			return 0, err
		}
		size += len(raw)
		clear(raw)
		if i > 0 && size > storage.MaxHeadBytes {
			return i, nil
		}
	}
	return min(pageWidth, len(entries)), nil
}

type pageReader[T any] struct {
	epoch   *Epoch
	store   storage.Store
	kind    storage.Kind
	seen    map[artifact.Digest]bool
	entries []T
}

func readPages[T any](ctx context.Context, e *Epoch, s storage.Store, kind storage.Kind, root artifact.Digest) ([]T, error) {
	reader := pageReader[T]{epoch: e, store: s, kind: kind, seen: map[artifact.Digest]bool{}}
	if err := reader.read(ctx, root, 0, true); err != nil {
		return nil, err
	}
	return reader.entries, nil
}

func (r *pageReader[T]) enter(id artifact.Digest) error {
	if len(r.seen) >= pageLimit || r.seen[id] {
		return artifact.ErrInvalid
	}
	r.seen[id] = true
	return nil
}

func (r *pageReader[T]) read(ctx context.Context, id artifact.Digest, level uint64, root bool) error {
	if err := r.enter(id); err != nil {
		return err
	}
	var p page[T]
	if err := r.epoch.get(ctx, r.store, r.kind, id, &p); err != nil {
		return err
	}
	return r.accept(ctx, &p, level, root)
}

func (r *pageReader[T]) accept(ctx context.Context, p *page[T], level uint64, root bool) error {
	if p.Kind != strings.TrimPrefix(string(r.kind), storage.ArtifactPrefix) || p.Level > 3 || !root && p.Level != level || p.Entries == nil || p.Children == nil {
		return artifact.ErrInvalid
	}
	if p.Level == 0 {
		if len(p.Children) != 0 || len(p.Entries) > pageWidth || !root && len(p.Entries) == 0 || len(r.entries)+len(p.Entries) > pageLimit {
			return artifact.ErrInvalid
		}
		r.entries = append(r.entries, p.Entries...)
		return nil
	}
	if len(p.Entries) != 0 || len(p.Children) == 0 || len(p.Children) > pageWidth {
		return artifact.ErrInvalid
	}
	return r.children(ctx, p)
}

func (r *pageReader[T]) children(ctx context.Context, p *page[T]) error {
	// Fetch only leaf siblings together. An interior child can bring its
	// own descendants, so keeping it serial bounds the outstanding wires.
	if p.Level != 1 || !storage.PrefersParallelReads(r.store) {
		for _, id := range p.Children {
			if err := r.read(ctx, id, p.Level-1, false); err != nil {
				return err
			}
		}
		return nil
	}
	for i := 0; i < len(p.Children); {
		if err := ctx.Err(); err != nil {
			return err
		}
		// Known repeats and exhausted budgets follow the original serial
		// path; otherwise a request could precede their rejection.
		if i+1 < len(p.Children) && r.canPair(p.Children[i], p.Children[i+1]) {
			if err := r.leafPair(ctx, [2]artifact.Digest{p.Children[i], p.Children[i+1]}); err != nil {
				return err
			}
			i += 2
			continue
		}
		if err := r.read(ctx, p.Children[i], 0, false); err != nil {
			return err
		}
		i++
	}
	return nil
}

func (r *pageReader[T]) canPair(a, b artifact.Digest) bool {
	return r.epoch.Identity != nil && len(r.seen) <= pageLimit-2 && a != b && !r.seen[a] && !r.seen[b]
}

func (r *pageReader[T]) leafPair(ctx context.Context, ids [2]artifact.Digest) error {
	fetchCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wires [2][]byte
	var errs [2]error
	var wg sync.WaitGroup
	for i := range ids {
		wg.Go(func() {
			wires[i], errs[i] = r.store.FetchHead(fetchCtx, r.kind, address(ids[i]))
			// The first failure wins in serial order. A later failure
			// cannot cancel the first read or replace its error.
			if i == 0 && errs[i] != nil {
				cancel()
			}
		})
	}
	wg.Wait()
	for i, id := range ids {
		if err := r.enter(id); err != nil {
			return err
		}
		if errs[i] != nil {
			return errs[i]
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		var p page[T]
		if err := r.epoch.openWire(r.kind, id, wires[i], &p); err != nil {
			return err
		}
		if err := r.accept(ctx, &p, 0, false); err != nil {
			return err
		}
	}
	return nil
}
