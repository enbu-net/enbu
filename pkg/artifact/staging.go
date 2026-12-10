package artifact

import (
	"context"
	"crypto/sha512"
	"io"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
)

// Stage reads from an isolated, durable store for this publication. Each
// material object is written locally before the Commit is staged.
func (w *Workspace) Stage(ctx context.Context, staging storage.Store, src io.Reader) (Material, error) {
	return w.withStore(staging).StageMaterial(ctx, src)
}

func (w *Workspace) StageEdit(ctx context.Context, staging storage.Store, signer signing.Signer, edits []Change) (Digest, error) {
	p, err := w.withStore(staging).PrepareEdit(ctx, signer, edits)
	if err != nil {
		return Digest{}, err
	}
	return p.Publish(ctx, staging)
}

func (w *Workspace) withStore(s storage.Store) *Workspace {
	view := *w
	repo := *w.repo
	repo.Store = s
	view.repo = &repo
	return &view
}

// SendStaged retransmits the exact encrypted objects after checking that the
// queued Commit belongs to the current Control. A stale epoch stays queued.
func (w *Workspace) SendStaged(ctx context.Context, staging storage.Store, id Digest, writer signing.PublicKey) error {
	frame, err := staging.FetchHead(ctx, storage.ArtifactCommit, "", address(id))
	if err != nil {
		return err
	}
	c, err := VerifyCommit(frame, id, w.epoch.Workspace, w.epoch.Scope, writer)
	if err != nil {
		return err
	}
	if c.Control != w.controls.Head.id || c.Keys != w.epoch.Keys {
		return ErrAuthority
	}
	if _, err := w.controls.Head.Writer(c.Scope, c.Author); err != nil {
		return err
	}
	view := w.withStore(staging)
	changes, err := view.readCommit(ctx, id)
	if err != nil {
		return err
	}
	for _, edit := range changes.Edits {
		for _, v := range edit.Observed {
			if !w.register.known[v] {
				return ErrDependency
			}
		}
	}
	if err := transferDependencies(ctx, staging, w.repo.Store); err != nil {
		return err
	}
	return w.repo.Store.Publish(ctx, storage.Object{Kind: storage.ArtifactCommit, Rev: address(sha512.Sum384(frame)), Head: frame})
}

func transferDependencies(ctx context.Context, from, to storage.Store) error {
	for _, kind := range []storage.Kind{storage.ArtifactChunk, storage.ArtifactManifest, storage.ArtifactChanges} {
		ids, err := from.Discover(ctx, kind, "")
		if err != nil {
			return err
		}
		for _, id := range ids {
			wire, err := from.FetchHead(ctx, kind, "", id)
			if err != nil {
				return err
			}
			if err := to.Publish(ctx, storage.Object{Kind: kind, Rev: id, Head: wire}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (w *Workspace) ControlID() Digest { return w.controls.Head.id }

func (w *Workspace) Accepted() []Digest {
	return slices.SortedFunc(maps.Keys(w.register.applied), compareDigest)
}

func (w *Workspace) KeysID() Digest { return w.epoch.Keys }
