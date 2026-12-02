package storage

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/opencontainers/go-digest"
)

// A pack holds copies of the heads of many objects of one scope, so a device
// that has not seen them reads them in a few requests instead of one each.
// It carries no authority and changes nothing storage shows: an object is
// still listed, and verified by whoever reads it, on its own; a pack only
// fills the head cache, and only with heads whose digest is their name. A
// pack someone damaged or made up is set aside and the heads are fetched one
// by one as before.
//
// Packs of the workspace-wide objects (Controls and join requests) have no
// scope, named p-<rev>; packs of one resource's objects (states, compaction
// records and key bundles) have its scope, named p-<scope>-<rev>.
//
// A pack either holds every head it was made from, or extends a base pack
// with the heads its base lacks, so a writer adds a small pack for what is
// new and a reader loads one chain. The head of a pack is small:
//
//	"EPK1" | uvarint(total) | uvarint(count) | base flag (0 or 1) [| base, 32 bytes] | sha256(payload), 32 bytes
//
// where total counts the heads of the whole chain and count those of this
// pack, and the payload is count entries of
//
//	kind letter | uvarint(len(head)) | head
const packMagic = "EPK1"

const (
	// minPackHeads is how many listed heads a pack chain must lack before a
	// writer adds a pack, and how many a reader must lack before it loads one.
	minPackHeads = 64
	// packAfterMisses is how many heads of a scope a reader fetches one by
	// one before it looks for a pack.
	packAfterMisses = 8
	// maxPackDepth bounds a chain: a writer whose new pack would make it
	// longer packs everything again instead.
	maxPackDepth = 4
	// maxPackCandidates bounds the packs a reader looks at in one scope, and
	// maxPackTries the chains it loads before giving up on packs.
	maxPackCandidates = 256
	maxPackTries      = 3
	// maxPackPayload keeps a pack well inside what storage accepts.
	maxPackPayload = MaxPayloadBytes - 1<<20
)

// packKinds are the kinds a pack of the scope may hold, in a fixed order.
func packKinds(scope string) []Kind {
	if scope == "" {
		return []Kind{KindControl, KindRequest}
	}
	return []Kind{KindState, KindCompaction, KindKeys}
}

func kindOfLetter(l byte, scope string) (Kind, bool) {
	for _, k := range packKinds(scope) {
		if letter, _ := k.letter(); letter[0] == l {
			return k, true
		}
	}
	return "", false
}

type packHead struct {
	total, count uint64
	base         digest.Digest // empty for a pack that holds everything
	payload      [sha256.Size]byte
}

func (h packHead) encode() []byte {
	out := []byte(packMagic)
	out = binary.AppendUvarint(out, h.total)
	out = binary.AppendUvarint(out, h.count)
	if h.base == "" {
		out = append(out, 0)
	} else {
		raw, _ := hexDigest(h.base)
		out = append(append(out, 1), raw...)
	}
	return append(out, h.payload[:]...)
}

var errBadPack = fmt.Errorf("%w: malformed pack", ErrCorrupt)

func hexDigest(d digest.Digest) ([]byte, error) {
	if err := ValidateDigest(d); err != nil {
		return nil, err
	}
	raw, err := hex.DecodeString(d.Encoded())
	if err != nil || len(raw) != sha256.Size {
		return nil, errBadPack
	}
	return raw, nil
}

func decodePackHead(b []byte) (packHead, error) {
	var h packHead
	rest, ok := bytes.CutPrefix(b, []byte(packMagic))
	if !ok {
		return h, errBadPack
	}
	var n int
	if h.total, n = binary.Uvarint(rest); n <= 0 {
		return h, errBadPack
	}
	rest = rest[n:]
	if h.count, n = binary.Uvarint(rest); n <= 0 {
		return h, errBadPack
	}
	rest = rest[n:]
	if len(rest) < 1 {
		return h, errBadPack
	}
	switch rest[0] {
	case 0:
		rest = rest[1:]
	case 1:
		if len(rest) < 1+sha256.Size {
			return h, errBadPack
		}
		h.base = digest.NewDigestFromBytes(digest.SHA256, rest[1:1+sha256.Size])
		rest = rest[1+sha256.Size:]
	default:
		return h, errBadPack
	}
	if len(rest) != sha256.Size || h.count == 0 || h.total < h.count || (h.base == "") != (h.total == h.count) {
		return h, errBadPack
	}
	copy(h.payload[:], rest)
	return h, nil
}

type packEntry struct {
	kind Kind
	rev  digest.Digest
	head []byte
}

func encodePackPayload(entries []packEntry) []byte {
	var out []byte
	for _, e := range entries {
		l, _ := e.kind.letter()
		out = append(out, l[0])
		out = binary.AppendUvarint(out, uint64(len(e.head)))
		out = append(out, e.head...)
	}
	return out
}

// decodePackPayload returns the entries of a payload, each a head whose
// digest names it, of a kind the scope holds.
func decodePackPayload(b []byte, scope string, count uint64) ([]packEntry, error) {
	var out []packEntry
	for len(b) > 0 {
		kind, ok := kindOfLetter(b[0], scope)
		if !ok {
			return nil, errBadPack
		}
		size, n := binary.Uvarint(b[1:])
		if n <= 0 || size == 0 || size > MaxHeadBytes {
			return nil, errBadPack
		}
		rest := b[1+n:]
		if uint64(len(rest)) < size {
			return nil, errBadPack
		}
		head := rest[:size]
		out = append(out, packEntry{kind: kind, rev: digest.FromBytes(head), head: head})
		b = rest[size:]
		if uint64(len(out)) > count {
			return nil, errBadPack
		}
	}
	if uint64(len(out)) != count {
		return nil, errBadPack
	}
	return out, nil
}

// loadedPack is a pack chain a reader loaded: every head it holds, by
// digest, and what a writer needs to extend it.
type loadedPack struct {
	rev   digest.Digest
	total uint64
	depth int
	heads map[digest.Digest]packEntry
}

// entry returns the head of rev the chain holds; a nil chain holds none.
func (p *loadedPack) entry(rev digest.Digest) (packEntry, bool) {
	if p == nil {
		return packEntry{}, false
	}
	e, ok := p.heads[rev]
	return e, ok
}

// errNoPack reports that scope has no pack chain that loads.
var errNoPack = errors.New("no pack chain loads")

// loadPacks reads the most complete pack chain of scope that loads, from the
// packs storage lists now, or fails with errNoPack.
func loadPacks(ctx context.Context, s Store, scope string) (*loadedPack, error) {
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
	return nil, errNoPack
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

func loadChain(ctx context.Context, s Store, scope string, top digest.Digest, heads map[digest.Digest]packHead, listed map[digest.Digest]bool) (*loadedPack, error) {
	p := &loadedPack{rev: top, total: heads[top].total, heads: map[digest.Digest]packEntry{}}
	rev := top
	for {
		h, ok := heads[rev]
		if !ok || !listed[rev] || p.depth == maxPackDepth {
			return nil, errBadPack
		}
		p.depth++
		data, err := ReadPayload(ctx, s, KindPack, scope, rev, maxPackPayload)
		if err != nil {
			return nil, err
		}
		if sha256.Sum256(data) != h.payload {
			return nil, errBadPack
		}
		entries, err := decodePackPayload(data, scope, h.count)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if _, dup := p.heads[e.rev]; dup {
				return nil, errBadPack
			}
			p.heads[e.rev] = e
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

// publishPack publishes a pack of entries on top of base (nil for one that
// holds everything) and returns it as a loaded chain.
func publishPack(ctx context.Context, s Store, scope string, base *loadedPack, entries []packEntry) (*loadedPack, error) {
	if len(entries) == 0 {
		return nil, errors.New("empty pack")
	}
	payload := encodePackPayload(entries)
	h := packHead{count: uint64(len(entries)), payload: sha256.Sum256(payload)}
	p := &loadedPack{heads: map[digest.Digest]packEntry{}, depth: 1}
	if base != nil {
		h.base, h.total = base.rev, base.total+h.count
		p.depth = base.depth + 1
		maps.Copy(p.heads, base.heads)
	} else {
		h.total = h.count
	}
	head := h.encode()
	p.rev, p.total = digest.FromBytes(head), h.total
	for _, e := range entries {
		p.heads[e.rev] = e
	}
	if err := s.Publish(ctx, Object{Kind: KindPack, Scope: scope, Rev: p.rev, Head: head, Payload: payload}); err != nil {
		return nil, err
	}
	return p, nil
}
