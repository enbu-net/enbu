package storage

import (
	"context"
	"errors"
	"io"

	"github.com/opencontainers/go-digest"
)

// Each object has a protocol name. Flat stores use all of them directly.
// Graph stores tag roots and keep the other objects as referenced layers.
const (
	ArtifactPrefix          = "a1-"
	ArtifactCommit     Kind = ArtifactPrefix + "commit"
	ArtifactControl    Kind = ArtifactPrefix + "control"
	ArtifactKeys       Kind = ArtifactPrefix + "keys"
	ArtifactGrant      Kind = ArtifactPrefix + "grant"
	ArtifactCheckpoint Kind = ArtifactPrefix + "checkpoint"
	ArtifactChanges    Kind = ArtifactPrefix + "changes"
	ArtifactManifest   Kind = ArtifactPrefix + "manifest"
	ArtifactChunk      Kind = ArtifactPrefix + "chunk"
	ArtifactBaseline   Kind = ArtifactPrefix + "baseline"
	ArtifactInventory  Kind = ArtifactPrefix + "inventory"
	ArtifactPage       Kind = ArtifactPrefix + "page"
	ArtifactRetirement Kind = ArtifactPrefix + "retirement"
)

// HeadLimit allows bounded space for CBOR and single-recipient age overhead.
func (k Kind) HeadLimit() int64 {
	const overhead = 64 << 10
	if k == ArtifactChunk {
		return MaxFrameBytes
	}
	if k.ArtifactObject() {
		return MaxHeadBytes + overhead
	}
	return MaxHeadBytes
}

// ReadHead verifies the entire CBOR frame against its content address.
func (k Kind) ReadHead(r io.ReaderAt, size int64, rev digest.Digest) ([]byte, error) {
	return k.readSizedHead(io.NewSectionReader(r, 0, size), size, rev)
}

func (k Kind) readSizedHead(r io.Reader, size int64, rev digest.Digest) ([]byte, error) {
	if err := k.checkHeadSize(size); err != nil {
		return nil, err
	}
	b := make([]byte, size)
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, err
	}
	if Sum(b) != rev {
		return nil, ErrCorrupt
	}
	return b, nil
}

// ReadHeadStream verifies an entire streamed frame against its content address.
// The reported size must match the body; -1 means an unknown size, so read only
// up to one byte past the bounded frame limit. No metadata read is necessary.
func (k Kind) ReadHeadStream(r io.Reader, size int64, rev digest.Digest) ([]byte, error) {
	if size == -1 {
		if !k.ArtifactObject() {
			return nil, ErrCorrupt
		}
		b, err := io.ReadAll(io.LimitReader(r, k.HeadLimit()+1))
		if err != nil {
			return nil, err
		}
		if err := k.checkHeadSize(int64(len(b))); err != nil {
			return nil, err
		}
		if Sum(b) != rev {
			return nil, ErrCorrupt
		}
		return b, nil
	}
	b, err := k.readSizedHead(r, size, rev)
	if err != nil {
		return nil, err
	}
	var extra [1]byte
	if n, err := io.ReadFull(r, extra[:]); n != 0 {
		return nil, ErrCorrupt
	} else if !errors.Is(err, io.EOF) {
		return nil, err
	}
	return b, nil
}

// VerifyHead checks the same complete frame and content address as ReadHead
// without retaining the body. This is for local read-back after publication;
// remote backends may prefer one complete read to avoid range requests.
func (k Kind) VerifyHead(r io.ReaderAt, size int64, rev digest.Digest) error {
	if err := k.checkHeadSize(size); err != nil {
		return err
	}
	const chunk = 32 << 10
	buf := make([]byte, min(size, chunk))
	h := Algorithm.Hash()
	reader := io.NewSectionReader(r, 0, size)
	for remaining := size; remaining > 0; {
		part := buf[:min(remaining, chunk)]
		if _, err := io.ReadFull(reader, part); err != nil {
			if remaining != size && errors.Is(err, io.EOF) {
				return io.ErrUnexpectedEOF
			}
			return err
		}
		if _, err := h.Write(part); err != nil {
			return err
		}
		remaining -= int64(len(part))
	}
	if digest.NewDigest(Algorithm, h) != rev {
		return ErrCorrupt
	}
	return nil
}

func (k Kind) checkHeadSize(size int64) error {
	if !k.ArtifactObject() || size <= 0 {
		return ErrCorrupt
	}
	if size > k.HeadLimit() {
		return ErrTooLarge
	}
	return nil
}

func (k Kind) ArtifactRoot() bool { return k == ArtifactControl || k == ArtifactCommit }

// ArtifactGraph reports whether reads need the root manifest to locate layers.
func ArtifactGraph(s Store) bool {
	g, ok := s.(interface{ UsesArtifactGraph() bool })
	return ok && g.UsesArtifactGraph()
}

// IndexArtifactRoot makes a graph store locate the layers a root published
// by reading only its manifest. Other stores, which need no locating, and
// graph stores without the shortcut read the root's head instead.
// NoteArtifactRoot tells s that this operation uses the root rev without
// fetching it (its record was verified earlier and kept in memory), so a
// store that locates dependencies through the roots it served can search
// that root too. Stores without such an index ignore it.
func NoteArtifactRoot(s Store, kind Kind, rev digest.Digest) {
	if n, ok := s.(interface {
		NoteArtifactRoot(kind Kind, rev digest.Digest)
	}); ok {
		n.NoteArtifactRoot(kind, rev)
	}
}

func IndexArtifactRoot(ctx context.Context, s Store, kind Kind, rev digest.Digest) error {
	if g, ok := s.(interface {
		IndexArtifactRoot(ctx context.Context, kind Kind, rev digest.Digest) error
	}); ok {
		return g.IndexArtifactRoot(ctx, kind, rev)
	}
	_, err := s.FetchHead(ctx, kind, rev)
	return err
}
