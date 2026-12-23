package repository

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
)

// Stage reads a material stream and writes large objects to the staging
// store before the Commit is staged.
func (w *Workspace) Stage(ctx context.Context, staging storage.Store, src io.Reader) (artifact.Material, error) {
	if w.preview {
		return artifact.Material{}, artifact.ErrDependency
	}
	sample := make([]byte, artifact.MaxInlineBytes+1)
	n, err := io.ReadFull(src, sample)
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		data := sample[:n]
		return artifact.Material{Inline: &data}, nil
	}
	if err != nil {
		return artifact.Material{}, err
	}
	ref, err := w.epoch.StoreBlob(ctx, staging, io.MultiReader(bytes.NewReader(sample), src))
	if err != nil {
		return artifact.Material{}, err
	}
	return artifact.Material{Blob: ref}, nil
}

func (w *Workspace) StageEdit(ctx context.Context, staging storage.Store, signer signing.Signer, edits []artifact.Change) (artifact.Digest, error) {
	return w.stageChange(ctx, staging, signer, edits, nil)
}

func (w *Workspace) stageChange(ctx context.Context, staging storage.Store, signer signing.Signer, edits []artifact.Change, origins []artifact.Digest) (artifact.Digest, error) {
	if w.preview {
		return artifact.Digest{}, artifact.ErrDependency
	}
	author, err := authorID(signer.Public())
	if err != nil {
		return artifact.Digest{}, err
	}
	if _, err := w.controls.Head.Writer(w.epoch.Scope, author); err != nil {
		return artifact.Digest{}, err
	}
	if err := w.register.CheckParents(edits); err != nil {
		return artifact.Digest{}, err
	}
	if err := checkWriteRoom(w.register.ReceiptCount(), len(edits)); err != nil {
		return artifact.Digest{}, err
	}
	edits = slices.Clone(edits)
	if err := w.fitChanges(ctx, staging, edits, len(origins)); err != nil {
		return artifact.Digest{}, err
	}
	changes := artifact.Changes{Kind: artifact.ChangesKind, Edits: edits, Origins: origins}
	rand.Read(changes.Nonce[:])
	publication, err := w.epoch.Prepare(ctx, staging, w.ControlID(), signer, &changes)
	if err != nil {
		return artifact.Digest{}, err
	}
	return publication.Publish(ctx, staging)
}

// SendStaged retransmits the exact encrypted objects after checking that the
// original Control and the current Control both allow the write in this epoch.
func (w *Workspace) SendStaged(ctx context.Context, staging storage.Store, id artifact.Digest, writer signing.PublicKey) error {
	if w.preview {
		return artifact.ErrDependency
	}
	frame, c, err := w.verifiedHeader(ctx, staging, id)
	if err != nil {
		return err
	}
	author, err := authorID(writer)
	if err != nil {
		return err
	}
	if c.Keys != w.epoch.Keys || c.Author != author {
		return artifact.ErrAuthority
	}
	if _, err := w.controls.Head.Writer(c.Scope, c.Author); err != nil {
		return err
	}
	objects := objectSet{}
	changes, err := w.epoch.readChanges(ctx, staging, c, verification{objects: objects})
	if err != nil {
		return err
	}
	if err := w.register.CheckParents(changes.Edits); err != nil {
		return err
	}
	// A staged edit may be resent after other writes filled the history:
	// the room left for the next cut is checked again, not only at staging.
	if !w.register.Applied(id) {
		if err := checkWriteRoom(w.register.ReceiptCount(), len(changes.Edits)); err != nil {
			return err
		}
	}
	if err := transferDependencies(ctx, staging, w.repo.Store, objects); err != nil {
		return err
	}
	return w.repo.Store.Publish(ctx, storage.Object{Kind: storage.ArtifactCommit, Rev: address(id), Head: frame})
}

// Transfer only the verified dependency graph. The outbox can also contain
// unrelated or incomplete objects, which must never become reachable.
func transferDependencies(ctx context.Context, from, to storage.Store, objects objectSet) error {
	for _, o := range objects.sorted() {
		rev := address(o.ID)
		wire, err := from.FetchHead(ctx, o.Kind, rev)
		if err != nil {
			return err
		}
		if storage.Sum(wire) != rev {
			return storage.ErrCorrupt
		}
		if err := to.Publish(ctx, storage.Object{Kind: o.Kind, Rev: rev, Head: wire}); err != nil {
			return err
		}
	}
	return nil
}

func (w *Workspace) ControlID() artifact.Digest { return w.controls.Head.id }

func (w *Workspace) KeysID() artifact.Digest { return w.epoch.Keys }

// fitChanges budgets the whole Commit. Only spill inline material when the
// encoded change would exceed the frame budget, never split an atomic edit.
func (w *Workspace) fitChanges(ctx context.Context, s storage.Store, edits []artifact.Change, originCount int) error {
	// Each origin is a CBOR byte string with a two-byte header.
	budget := artifact.MaxFrameBytes - 128 - originCount*(len(artifact.Digest{})+2)
	for i := range edits {
		edit := &edits[i]
		raw, err := artifact.EncodeFrame(edit)
		if err != nil {
			return err
		}
		size := len(raw)
		clear(raw)
		if edit.Value != nil && edit.Value.Material.Inline != nil {
			// Reserve enough for a reference before admitting inline bytes.
			size += min(0, 128-len(*edit.Value.Material.Inline))
		}
		budget -= size
	}
	for i := range edits {
		v := edits[i].Value
		if v == nil || v.Material.Inline == nil {
			continue
		}
		data := *v.Material.Inline
		if extra := len(data) - 128; extra <= 0 || extra <= budget {
			budget -= max(0, extra)
			continue
		}
		ref, err := w.epoch.StoreBlob(ctx, s, bytes.NewReader(data))
		if err != nil {
			return err
		}
		copyValue := *v
		copyValue.Material = artifact.Material{Blob: ref}
		edits[i].Value = &copyValue
	}
	return nil
}

func (w *Workspace) StagedOutsideEpoch(ctx context.Context, s storage.Store, id artifact.Digest) (bool, error) {
	_, c, err := w.verifiedHeader(ctx, s, id)
	if err != nil {
		return false, err
	}
	return c.Keys != w.epoch.Keys, nil
}

// Reviewed checks the exact live set presented to the person resolving it.
func (w *Workspace) Reviewed(item artifact.ID, versions []artifact.Version) bool {
	return !w.preview && len(versions) > 1 && slices.Equal(w.register.Heads(item), versions)
}

// StageCandidate copies a reviewed value into a new publication. External
// material gets fresh ciphertext so its source can be pruned independently.
func (w *Workspace) StageCandidate(ctx context.Context, stage storage.Store, v artifact.Version) (*artifact.Artifact, error) {
	if w.preview || !w.register.Live(v) {
		return nil, artifact.ErrConflict
	}
	value, found := w.values[v]
	if !found {
		return nil, artifact.ErrDependency
	}
	out := cloneArtifact(value)
	if out != nil && out.Material.Blob != nil {
		ref, err := w.epoch.copyBlobBetween(ctx, w.repo.Store, stage, w.epoch, out.Material.Blob)
		if err != nil {
			return nil, err
		}
		out.Material.Blob = ref
	}
	return out, nil
}
