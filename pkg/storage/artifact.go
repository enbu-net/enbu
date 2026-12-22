package storage

import (
	"context"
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
	if !k.ArtifactObject() || size <= 0 {
		return nil, ErrCorrupt
	}
	if size > k.HeadLimit() {
		return nil, ErrTooLarge
	}
	b := make([]byte, size)
	if _, err := io.ReadFull(io.NewSectionReader(r, 0, size), b); err != nil {
		return nil, err
	}
	if Sum(b) != rev {
		return nil, ErrCorrupt
	}
	return b, nil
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
