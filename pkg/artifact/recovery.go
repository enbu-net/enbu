package artifact

import (
	"context"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

type recoveryStore struct {
	storage.Store
	staged storage.Store
}

func (s recoveryStore) FetchHead(ctx context.Context, kind storage.Kind, scope string, id digest.Digest) ([]byte, error) {
	wire, err := s.Store.FetchHead(ctx, kind, scope, id)
	if err != nil {
		return nil, err
	}
	if err := s.staged.Publish(ctx, storage.Object{Kind: kind, Scope: scope, Rev: id, Head: wire}); err != nil {
		return nil, err
	}
	return wire, nil
}

// PreserveRecovery verifies an accepted old-epoch Commit again and copies its
// exact signed and encrypted objects to the device's recovery store.
func (w *Workspace) PreserveRecovery(ctx context.Context, stash storage.Store, device Digest, identity agefile.Identity, id Digest) error {
	view := w.withStore(recoveryStore{Store: w.repo.Store, staged: stash})
	header, err := view.commitHeader(ctx, id)
	if err != nil {
		return err
	}
	if header.Keys == w.epoch.Keys {
		return ErrDependency
	}
	epoch, err := view.historicalEpoch(ctx, device, header.Keys, identity)
	if err != nil {
		return err
	}
	view.epoch = epoch
	_, err = view.readCommit(ctx, id)
	return err
}

// RecoveryChanges validates the archived changes and re-encrypts their
// material into the active epoch's staging store. The original observed
// versions are preserved for the caller to review and submit.
func (w *Workspace) RecoveryChanges(ctx context.Context, stash, staging storage.Store, device Digest, identity agefile.Identity, id Digest) ([]Change, error) {
	view := w.withStore(stash)
	header, err := view.commitHeader(ctx, id)
	if err != nil {
		return nil, err
	}
	epoch, err := view.historicalEpoch(ctx, device, header.Keys, identity)
	if err != nil {
		return nil, err
	}
	view.epoch = epoch
	changes, err := view.readCommit(ctx, id)
	if err != nil {
		return nil, err
	}
	for i := range changes.Edits {
		edit := &changes.Edits[i]
		if edit.Value == nil || edit.Value.Material.Blob == nil {
			continue
		}
		ref := edit.Value.Material.Blob
		next, err := epoch.copyBlobBetween(ctx, stash, staging, w.epoch, ref)
		if err != nil {
			return nil, err
		}
		edit.Value.Material = Material{Blob: next}
	}
	return changes.Edits, nil
}
