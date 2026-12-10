package artifact

import (
	"context"
	"io"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/storage"
)

// RekeyCandidate prepares one verified live version for the new epoch's
// encrypted baseline. A failed transfer can leave unreachable chunks, but
// returns no usable candidate and cannot activate a partial cut.
func (e *Epoch) RekeyCandidate(ctx context.Context, s storage.Store, next *Epoch, c *Candidate) (*Candidate, error) {
	if c == nil || e.Workspace != next.Workspace || e.Scope != next.Scope || e.Keys == next.Keys || e.Recipient == next.Recipient {
		return nil, ErrInvalid
	}
	result := Candidate{Version: c.Version}
	if c.Value == nil {
		return &result, nil
	}
	if !c.Value.valid() {
		return nil, ErrInvalid
	}
	a := *c.Value
	a.Metadata.Tags = slices.Clone(a.Metadata.Tags)
	a.Metadata.Annotations = maps.Clone(a.Metadata.Annotations)
	if a.Material.Blob == nil {
		data := slices.Clone(*a.Material.Inline)
		a.Material.Inline = &data
	} else {
		ref, err := e.copyBlob(ctx, s, next, a.Material.Blob)
		if err != nil {
			return nil, err
		}
		a.Material = Material{Blob: ref}
	}
	result.Value = &a
	return &result, nil
}

func (e *Epoch) copyBlob(ctx context.Context, s storage.Store, next *Epoch, ref *BlobReference) (*BlobReference, error) {
	return e.copyBlobBetween(ctx, s, s, next, ref)
}

func (e *Epoch) copyBlobBetween(ctx context.Context, from, to storage.Store, next *Epoch, ref *BlobReference) (*BlobReference, error) {
	stream, cancel := context.WithCancel(ctx)
	defer cancel()
	r, w := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := e.LoadBlob(stream, from, ref, w)
		_ = w.CloseWithError(err)
		done <- err
	}()
	dst, err := next.StoreBlob(stream, to, r)
	_ = r.CloseWithError(err)
	cancel()
	readErr := <-done
	if err != nil {
		return nil, err
	}
	if readErr != nil {
		return nil, readErr
	}
	if dst.Size != ref.Size || dst.SHA384 != ref.SHA384 {
		return nil, ErrInvalid
	}
	return dst, nil
}
