package repository

import (
	"context"
	"crypto/sha512"
	"io"
	"math"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
)

// LoadBlob writes to a private staging sink. Only after it returns success may
// the caller install the staged bytes as a file or pass them to an application.
func (e *Epoch) LoadBlob(ctx context.Context, s storage.Store, ref *artifact.BlobReference, staging io.Writer) error {
	return e.loadBlob(ctx, s, ref, staging, nil)
}

func (e *Epoch) loadBlob(ctx context.Context, s storage.Store, ref *artifact.BlobReference, staging io.Writer, objects objectSet) error {
	hash := sha512.New384()
	root := child{Size: ref.Size, Object: ref.Manifest}
	r := blobReader{objects: objects, epoch: e, store: s, staging: io.MultiWriter(staging, hash)}
	if err := r.visit(ctx, &root, -1); err != nil {
		return err
	}
	if artifact.Digest(hash.Sum(nil)) != ref.SHA384 {
		return artifact.ErrInvalid
	}
	return nil
}

type blobReader struct {
	objects objectSet
	epoch   *Epoch
	store   storage.Store
	staging io.Writer
}

func (r *blobReader) visit(ctx context.Context, c *child, expected int) error {
	var m manifest
	if err := r.epoch.get(ctx, r.store, storage.ArtifactManifest, c.Object, &m); err != nil {
		return err
	}
	if m.Kind != manifestKind || m.Level > 63 || expected >= 0 && uint64(expected) != m.Level || len(m.Children) == 0 || len(m.Children) > manifestFanout {
		return artifact.ErrInvalid
	}
	if !m.validSizes(c.Size) {
		return artifact.ErrInvalid
	}
	for i := range m.Children {
		item := &m.Children[i]
		if m.Level == 0 {
			if err := r.chunk(ctx, item); err != nil {
				return err
			}
		} else if err := r.visit(ctx, item, int(m.Level)-1); err != nil {
			return err
		}
	}
	r.objects.add(storage.ArtifactManifest, c.Object)
	return nil
}

// A level-zero child is a chunk; every additional level can cover at most
// fanout times as much data. Saturate at the wire range, not a file-size cap.
func maxChildSize(level uint64) uint64 {
	limit := uint64(chunkBytes)
	for ; level > 0; level-- {
		if limit > math.MaxUint64/manifestFanout {
			return math.MaxUint64
		}
		limit *= manifestFanout
	}
	return limit
}

// Check the whole page before fetching its children. Shared objects must
// agree on length but each occurrence contributes to the plaintext size.
func (m *manifest) validSizes(size uint64) bool {
	limit := maxChildSize(m.Level)
	seen := make(map[artifact.Digest]uint64, len(m.Children))
	remaining := size
	for i := range m.Children {
		item := &m.Children[i]
		if item.Size > limit || item.Size > remaining {
			return false
		}
		if item.Size == 0 && (size != 0 || len(m.Children) != 1 || m.Level != 0) {
			return false
		}
		if n, ok := seen[item.Object]; ok && n != item.Size {
			return false
		}
		seen[item.Object] = item.Size
		remaining -= item.Size
	}
	return remaining == 0
}

func (r *blobReader) chunk(ctx context.Context, item *child) error {
	var c chunk
	if err := r.epoch.get(ctx, r.store, storage.ArtifactChunk, item.Object, &c); err != nil {
		return err
	}
	defer clear(c.Data)
	if c.Kind != chunkKind || c.Data == nil || uint64(len(c.Data)) != item.Size {
		return artifact.ErrInvalid
	}
	r.objects.add(storage.ArtifactChunk, item.Object)
	_, err := r.staging.Write(c.Data)
	return err
}
