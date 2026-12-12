package repository

import (
	"bytes"
	"context"
	"crypto/sha512"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
)

// Base is a device-local copy of a confirmed version, never a remote edit.
// For an external value the copy retains the verified bytes separately from
// the original reference so normal wire limits still apply to the candidate.
type Base struct {
	Candidate artifact.Candidate
	Data      []byte
}

func (w *Workspace) CaptureBase(ctx context.Context, v artifact.Version) (*Base, bool, error) {
	a := w.values[v]
	if w.preview || a == nil || a.Material.Identity().Size > artifact.MaxMergeBytes {
		return nil, false, nil
	}
	b := &Base{Candidate: artifact.Candidate{Version: v, Value: a}}
	if a.Material.Blob != nil {
		var dst bytes.Buffer
		if err := w.readMaterial(ctx, a.Material, &dst); err != nil {
			return nil, false, err
		}
		b.Data = dst.Bytes()
	}
	return b, true, nil
}

func (b *Base) validFor(v artifact.Version) bool {
	if b == nil || b.Candidate.Version != v || b.Candidate.Value == nil || !b.Candidate.Value.Valid() {
		return false
	}
	m := b.Candidate.Value.Material
	if m.Blob == nil {
		return true
	}
	return len(b.Data) <= artifact.MaxMergeBytes && uint64(len(b.Data)) == m.Blob.Size && sha512.Sum384(b.Data) == m.Blob.SHA384
}

// NeededBase keeps the common ancestor of live alternatives after a local
// push advances its tracking record. The working-copy base has its own pin.
func (w *Workspace) NeededBase(v artifact.Version) bool {
	heads := w.register.Heads(v.Artifact)
	if len(heads) < 2 {
		return false
	}
	for _, head := range heads {
		if slices.Contains(w.register.Observed(head), v) {
			return true
		}
	}
	return false
}
