package storage

import (
	"io"
	"strings"

	"github.com/opencontainers/go-digest"
)

// Each v2 object has a protocol name. Flat stores use all of them directly.
// Graph stores tag roots and keep the other objects as referenced layers.
const (
	ArtifactCommit     Kind = "a2-commit"
	ArtifactControl    Kind = "a2-control"
	ArtifactKeys       Kind = "a2-keys"
	ArtifactGrant      Kind = "a2-grant"
	ArtifactCheckpoint Kind = "a2-checkpoint"
	ArtifactChanges    Kind = "a2-changes"
	ArtifactManifest   Kind = "a2-manifest"
	ArtifactChunk      Kind = "a2-chunk"
	ArtifactBaseline   Kind = "a2-baseline"
	ArtifactInventory  Kind = "a2-inventory"
	ArtifactPage       Kind = "a2-page"
	ArtifactRetirement Kind = "a2-retirement"
)

func (k Kind) ArtifactObject() bool {
	letter, ok := k.Letter()
	return ok && strings.HasPrefix(letter, "a2-")
}

// HeadLimit allows bounded space for CBOR and single-recipient age overhead.
func (k Kind) HeadLimit() int64 {
	const overhead = 64 << 10
	if k == ArtifactChunk {
		return 4<<20 + overhead
	}
	if k.ArtifactObject() {
		return MaxHeadBytes + overhead
	}
	return MaxHeadBytes
}

// ReadHead reads the raw CBOR representation in version 2. The offset returned
// points to EOF because the entire object participates in its content address.
func (k Kind) ReadHead(r io.ReaderAt, size int64, rev digest.Digest) ([]byte, int64, error) {
	if !k.ArtifactObject() {
		return ReadHead(r, size, rev)
	}
	if size <= 0 || size > k.HeadLimit() {
		return nil, 0, ErrTooLarge
	}
	b := make([]byte, size)
	if _, err := io.ReadFull(io.NewSectionReader(r, 0, size), b); err != nil {
		return nil, 0, err
	}
	if Sum(b) != rev {
		return nil, 0, ErrCorrupt
	}
	return b, size, nil
}

// ArtifactRepository selects a publication-scoped transport. A graph backend
// holds dependencies until a signed Control or Commit anchors them. Do not
// share the resulting store between concurrent operations.
func ArtifactRepository(s Store) Store {
	if provider, ok := s.(interface{ ForArtifacts() Store }); ok {
		return provider.ForArtifacts()
	}
	return s
}

func (k Kind) ArtifactRoot() bool { return k == ArtifactControl || k == ArtifactCommit }

// ArtifactGraph reports whether reads locate layers through a root manifest
// and only roots are individually addressable for deletion.
func ArtifactGraph(s Store) bool {
	_, ok := s.(interface{ ForArtifacts() Store })
	return ok
}
