package repository

import (
	"context"
	"crypto/sha512"
	"errors"
	"io"
	"math"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
)

const chunkBytes = 4 << 20
const manifestFanout = 256
const chunkKind = "chunk"
const manifestKind = "manifest"

type chunk struct {
	_    struct{} `cbor:",toarray"`
	Kind string
	Data []byte
}
type child struct {
	_      struct{} `cbor:",toarray"`
	Size   uint64
	Object artifact.Digest
}
type manifest struct {
	_        struct{} `cbor:",toarray"`
	Kind     string
	Level    uint64
	Children []child
}

type blobWriter struct {
	epoch  *Epoch
	store  storage.Store
	levels [][]child
	fanout int
}

func (w *blobWriter) push(ctx context.Context, level uint64, c child) error {
	if level == uint64(len(w.levels)) {
		w.levels = append(w.levels, nil)
	}
	w.levels[level] = append(w.levels[level], c)
	if len(w.levels[level]) < w.fanout {
		return nil
	}
	parent, err := w.flush(ctx, level)
	if err != nil {
		return err
	}
	return w.push(ctx, level+1, parent)
}

func (w *blobWriter) flush(ctx context.Context, level uint64) (child, error) {
	items := w.levels[level]
	var size uint64
	for _, c := range items {
		if math.MaxUint64-size < c.Size {
			return child{}, artifact.ErrInvalid
		}
		size += c.Size
	}
	id, err := w.epoch.put(ctx, w.store, storage.ArtifactManifest, &manifest{Kind: manifestKind, Level: level, Children: items})
	w.levels[level] = nil
	return child{Size: size, Object: id}, err
}

// StoreBlob uploads chunk and manifest dependencies with memory bounded by the
// chunk size and tree height. Empty input is a valid zero-length blob.
func (e *Epoch) StoreBlob(ctx context.Context, s storage.Store, r io.Reader) (*artifact.BlobReference, error) {
	return e.storeBlob(ctx, s, r, chunkBytes, manifestFanout)
}

func (e *Epoch) storeBlob(ctx context.Context, s storage.Store, r io.Reader, width, fanout int) (*artifact.BlobReference, error) {
	w := blobWriter{epoch: e, store: s, fanout: fanout}
	hash := sha512.New384()
	buf := make([]byte, width)
	defer clear(buf)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, err := io.ReadFull(r, buf)
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, err
		}
		if n == 0 && len(w.levels) > 0 {
			break
		}
		data := buf[:n]
		id, putErr := e.put(ctx, s, storage.ArtifactChunk, &chunk{Kind: chunkKind, Data: data})
		if putErr != nil {
			return nil, putErr
		}
		hash.Write(data)
		if err := w.push(ctx, 0, child{Size: uint64(len(data)), Object: id}); err != nil {
			return nil, err
		}
		if err != nil {
			break
		}
	}
	// Flushing a partial page can grow the tree by one level.
	for level := uint64(0); ; level++ {
		if len(w.levels[level]) == 0 {
			continue
		}
		root, err := w.flush(ctx, level)
		if err != nil {
			return nil, err
		}
		if level == uint64(len(w.levels))-1 {
			return &artifact.BlobReference{Size: root.Size, Manifest: root.Object, SHA384: artifact.Digest(hash.Sum(nil))}, nil
		}
		if err := w.push(ctx, level+1, root); err != nil {
			return nil, err
		}
	}
}
