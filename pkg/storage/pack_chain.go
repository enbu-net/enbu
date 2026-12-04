package storage

import (
	"cmp"
	"context"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"iter"
	"maps"
	"slices"

	"github.com/opencontainers/go-digest"
)

// Packs is a pack chain a reader loaded: every head it holds, by
// digest, and what a writer needs to extend it.
type Packs struct {
	rev   digest.Digest
	total uint64
	depth int
	heads map[digest.Digest]PackEntry
}

// Entry returns the head of rev the chain holds; a nil chain holds none.
func (p *Packs) Entry(rev digest.Digest) (PackEntry, bool) {
	if p == nil {
		return PackEntry{}, false
	}
	e, ok := p.heads[rev]
	return e, ok
}

// Total is how many heads the chain holds.
func (p *Packs) Total() uint64 { return p.total }

// Depth is how many packs the chain has.
func (p *Packs) Depth() int { return p.depth }

// All yields every head the chain holds, by revision.
func (p *Packs) All() iter.Seq2[digest.Digest, PackEntry] {
	return func(yield func(digest.Digest, PackEntry) bool) {
		if p == nil {
			return
		}
		for rev, e := range p.heads {
			if !yield(rev, e) {
				return
			}
		}
	}
}

// ErrNoPack reports that scope has no pack chain that loads.
var ErrNoPack = errors.New("no pack chain loads")

// LoadPacks reads the most complete pack chain of scope that loads, from the
// packs storage lists now, or fails with errNoPack.
func LoadPacks(ctx context.Context, s Store, scope string) (*Packs, error) {
	revs, err := s.Discover(ctx, KindPack, scope)
	if err != nil {
		return nil, err
	}
	if len(revs) > maxPackCandidates {
		revs = revs[len(revs)-maxPackCandidates:]
	}
	heads, listed, err := fetchPackHeads(ctx, s, scope, revs)
	if err != nil {
		return nil, err
	}
	for i, rev := range packOrder(heads) {
		if i == maxPackTries {
			break
		}
		p, err := loadChain(ctx, s, scope, rev, heads, listed)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err == nil {
			return p, nil
		}
	}
	return nil, ErrNoPack
}

// fetchPackHeads reads the heads of the packs revs names, skipping any that
// fails to fetch or decode; listed holds every rev.
func fetchPackHeads(ctx context.Context, s Store, scope string, revs []digest.Digest) (map[digest.Digest]packHead, map[digest.Digest]bool, error) {
	listed := make(map[digest.Digest]bool, len(revs))
	heads := make(map[digest.Digest]packHead, len(revs))
	for _, rev := range revs {
		listed[rev] = true
		b, err := s.FetchHead(ctx, KindPack, scope, rev)
		if err != nil {
			if ctx.Err() != nil {
				return nil, nil, ctx.Err()
			}
			continue
		}
		if h, err := decodePackHead(b); err == nil {
			heads[rev] = h
		}
	}
	return heads, listed, nil
}

// packOrder lists the packs the most complete chain first; the digest breaks
// ties so every device picks the same one.
func packOrder(heads map[digest.Digest]packHead) []digest.Digest {
	order := make([]digest.Digest, 0, len(heads))
	for rev := range heads {
		order = append(order, rev)
	}
	slices.SortFunc(order, func(a, b digest.Digest) int {
		if c := cmp.Compare(heads[b].total, heads[a].total); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})
	return order
}

func loadChain(ctx context.Context, s Store, scope string, top digest.Digest, heads map[digest.Digest]packHead, listed map[digest.Digest]bool) (*Packs, error) {
	p := &Packs{rev: top, total: heads[top].total, heads: map[digest.Digest]PackEntry{}}
	rev := top
	for {
		h, ok := heads[rev]
		if !ok || !listed[rev] || p.depth == MaxPackDepth {
			return nil, errBadPack
		}
		p.depth++
		data, err := ReadPayload(ctx, s, KindPack, scope, rev, maxPackPayload)
		if err != nil {
			return nil, err
		}
		if sha512.Sum384(data) != h.payload {
			return nil, errBadPack
		}
		entries, err := decodePackPayload(data, scope, h.count)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if _, dup := p.heads[e.Rev]; dup {
				return nil, errBadPack
			}
			p.heads[e.Rev] = e
		}
		if h.base == "" {
			break
		}
		if heads[h.base].total != h.total-h.count {
			return nil, errBadPack
		}
		rev = h.base
	}
	if uint64(len(p.heads)) != p.total {
		return nil, errBadPack
	}
	return p, nil
}

// PublishPack publishes a pack of entries on top of base (nil for one that
// holds everything) and returns it as a loaded chain.
func PublishPack(ctx context.Context, s Store, scope string, base *Packs, entries []PackEntry) (*Packs, error) {
	if len(entries) == 0 {
		return nil, errors.New("empty pack")
	}
	payload := encodePackPayload(entries)
	h := packHead{count: uint64(len(entries)), payload: sha512.Sum384(payload)}
	p := &Packs{heads: map[digest.Digest]PackEntry{}, depth: 1}
	if base != nil {
		h.base, h.total = base.rev, base.total+h.count
		p.depth = base.depth + 1
		maps.Copy(p.heads, base.heads)
	} else {
		h.total = h.count
	}
	head := h.encode()
	p.rev, p.total = Sum(head), h.total
	for _, e := range entries {
		p.heads[e.Rev] = e
	}
	if err := s.Publish(ctx, Object{Kind: KindPack, Scope: scope, Rev: p.rev, Head: head, Payload: payload}); err != nil {
		return nil, err
	}
	return p, nil
}

// PlanPack is the pack a writer adds over the chain base: the entries it
// lacks (missing) on top of it, or every listed head (all) in a new chain
// once base would grow past MaxPackDepth, cut to what one pack holds.
func PlanPack(base *Packs, missing, all []PackEntry) (*Packs, []PackEntry) {
	if base == nil || base.depth >= MaxPackDepth {
		return nil, withinPayload(all)
	}
	return base, withinPayload(missing)
}

// withinPayload keeps the entries that fit in one pack, in order.
func withinPayload(entries []PackEntry) []PackEntry {
	size := 0
	for i, e := range entries {
		size += 1 + binary.MaxVarintLen64 + len(e.Head)
		if size > maxPackPayload {
			return entries[:i]
		}
	}
	return entries
}
