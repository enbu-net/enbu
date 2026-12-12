package repository

import (
	"bytes"
	"context"
	"io"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
)

// ReadView keeps the exact observed set even for equal or derived values.
// A derived result is not itself a Version and never publishes a resolution.
func (w *Workspace) ReadView(ctx context.Context, id artifact.ID) (*artifact.MergeView, error) {
	if w.preview {
		return nil, artifact.ErrDependency
	}
	versions := w.register.Heads(id)
	if len(versions) == 0 {
		return nil, storage.ErrNotFound
	}
	first := w.values[versions[0]]
	if slices.ContainsFunc(versions, func(v artifact.Version) bool { return !artifact.Equivalent(first, w.values[v]) }) {
		return w.mergeView(ctx, versions)
	}
	if first == nil {
		return nil, storage.ErrNotFound
	}
	value := cloneArtifact(first)
	return &artifact.MergeView{Observed: versions, Metadata: value.Metadata, Material: value.Material}, nil
}

func (w *Workspace) mergeView(ctx context.Context, versions []artifact.Version) (*artifact.MergeView, error) {
	if len(versions) != 2 {
		return nil, artifact.ErrConflict
	}
	parents := w.register.Observed(versions[0])
	if len(parents) != 1 {
		return nil, artifact.ErrConflict
	}
	base := parents[0]
	candidates := make([]artifact.MergeCandidate, 0, 2)
	for _, v := range versions {
		c := &artifact.Change{Artifact: v.Artifact, Value: w.values[v], Observed: w.register.Observed(v)}
		candidates = append(candidates, artifact.MergeCandidate{Version: v, Change: c})
	}
	value := w.values[base]
	var saved *Base
	if value == nil && w.loadBase != nil && w.register.Known(base) {
		var err error
		saved, err = w.loadBase(base)
		if err != nil {
			return nil, err
		}
		if !saved.validFor(base) {
			return nil, artifact.ErrConflict
		}
		value = saved.Candidate.Value
	}
	load := func(ref *artifact.BlobReference) ([]byte, error) {
		if saved != nil && ref == value.Material.Blob {
			return saved.Data, nil
		}
		var buf bytes.Buffer
		if err := w.epoch.LoadBlob(ctx, w.repo.Store, ref, &buf); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	}
	merged, err := artifact.PreviewMergeView(base, value, candidates, load)
	if err != nil {
		return nil, err
	}
	if merged == nil {
		return nil, artifact.ErrConflict
	}
	return merged, nil
}

// ExportView must write to a private staging destination, just like Read.
func (w *Workspace) ExportView(ctx context.Context, id artifact.ID, dst io.Writer) (*artifact.MergeView, error) {
	view, err := w.ReadView(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := w.WriteView(ctx, view, dst); err != nil {
		return nil, err
	}
	return view, nil
}

func (w *Workspace) WriteView(ctx context.Context, view *artifact.MergeView, dst io.Writer) error {
	if w.preview || view == nil || view.Material.Inline == nil && view.Material.Blob == nil {
		return artifact.ErrInvalid
	}
	return w.readMaterial(ctx, view.Material, dst)
}
