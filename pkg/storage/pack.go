package storage

import (
	"bytes"
	"crypto/sha512"
	"encoding/binary"
	"encoding/hex"
	"fmt"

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
// Packs of the Controls have no scope, named p-<rev> (join requests are read
// one by one, newest first); packs of one resource's objects (states, compaction
// records and key bundles) have its scope, named p-<scope>-<rev>.
//
// A pack either holds every head it was made from, or extends a base pack
// with the heads its base lacks, so a writer adds a small pack for what is
// new and a reader loads one chain. The head of a pack is small:
//
//	"EPK1" | uvarint(total) | uvarint(count) | base flag (0 or 1) [| base, 48 bytes] | sha384(payload), 48 bytes
//
// where total counts the heads of the whole chain and count those of this
// pack, and the payload is count entries of
//
//	kind letter | uvarint(len(head)) | head
const packMagic = "EPK1"

const (
	// MaxPackDepth bounds a chain: a writer whose new pack would make it
	// longer packs everything again instead.
	MaxPackDepth = 4
	// maxPackCandidates bounds the packs a reader looks at in one scope, and
	// maxPackTries the chains it loads before giving up on packs.
	maxPackCandidates = 256
	maxPackTries      = 3
	// maxPackPayload keeps a pack well inside what storage accepts.
	maxPackPayload = MaxPayloadBytes - 1<<20
)

// PackKinds are the kinds a pack of the scope may hold, in a fixed order.
func PackKinds(scope string) []Kind {
	if scope == "" {
		return []Kind{KindControl}
	}
	return []Kind{KindState, KindCompaction, KindKeys}
}

func kindOfLetter(l byte, scope string) (Kind, bool) {
	for _, k := range PackKinds(scope) {
		if letter, _ := k.Letter(); letter[0] == l {
			return k, true
		}
	}
	return "", false
}

type packHead struct {
	total, count uint64
	base         digest.Digest // empty for a pack that holds everything
	payload      [sha512.Size384]byte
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
	if err != nil || len(raw) != sha512.Size384 {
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
		if len(rest) < 1+sha512.Size384 {
			return h, errBadPack
		}
		h.base = digest.NewDigestFromBytes(Algorithm, rest[1:1+sha512.Size384])
		rest = rest[1+sha512.Size384:]
	default:
		return h, errBadPack
	}
	if len(rest) != sha512.Size384 || h.count == 0 || h.total < h.count || (h.base == "") != (h.total == h.count) {
		return h, errBadPack
	}
	copy(h.payload[:], rest)
	return h, nil
}

type PackEntry struct {
	Kind Kind
	Rev  digest.Digest
	Head []byte
}

func encodePackPayload(entries []PackEntry) []byte {
	var out []byte
	for _, e := range entries {
		l, _ := e.Kind.Letter()
		out = append(out, l[0])
		out = binary.AppendUvarint(out, uint64(len(e.Head)))
		out = append(out, e.Head...)
	}
	return out
}

// decodePackPayload returns the entries of a payload, each a head whose
// digest names it, of a kind the scope holds.
func decodePackPayload(b []byte, scope string, count uint64) ([]PackEntry, error) {
	var out []PackEntry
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
		out = append(out, PackEntry{Kind: kind, Rev: Sum(head), Head: head})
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
