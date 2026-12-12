package repository

import (
	"context"
	"slices"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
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
func (w *Workspace) PreserveRecovery(ctx context.Context, stash storage.Store, device artifact.Digest, identity agefile.Identity, id artifact.Digest) error {
	from := recoveryStore{Store: w.repo.Store, staged: stash}
	return w.readOutsideCut(ctx, from, device, identity, id, verification{})
}

func (w *Workspace) readOutsideCut(ctx context.Context, from storage.Store, device artifact.Digest, identity agefile.Identity, id artifact.Digest, check verification) error {
	_, header, err := w.verifiedHeader(ctx, from, id)
	if err != nil {
		return err
	}
	if header.Keys == w.epoch.Keys {
		return artifact.ErrDependency
	}
	epoch, err := w.openHistoricalEpoch(ctx, from, device, header.Keys, identity)
	if err != nil {
		return err
	}
	_, err = epoch.readChanges(ctx, from, header, check)
	return err
}

// StageRecovery binds the reviewed source to the replacement so that a
// normal retry, another device, and later cuts all see the same result.
func (w *Workspace) StageRecovery(ctx context.Context, stash, staging storage.Store, signer signing.Signer, identity agefile.Identity, old artifact.Digest) (artifact.Digest, error) {
	device, err := authorID(signer.Public())
	if err != nil {
		return artifact.Digest{}, err
	}
	changes, err := w.recoverChanges(ctx, stash, staging, device, identity, old)
	if err != nil {
		return artifact.Digest{}, err
	}
	changes.Origins = append(changes.Origins, old)
	slices.SortFunc(changes.Origins, artifact.CompareDigest)
	return w.stageChange(ctx, staging, signer, changes.Edits, changes.Origins)
}

// Verify the archived edit and translate its parents into the current epoch.
func (w *Workspace) recoverChanges(ctx context.Context, stash, staging storage.Store, device artifact.Digest, identity agefile.Identity, id artifact.Digest) (*artifact.Changes, error) {
	epoch, changes, err := w.verifiedRecovery(ctx, stash, device, identity, id)
	if err != nil {
		return nil, err
	}
	for i := range changes.Edits {
		edit := &changes.Edits[i]
		if err := w.resolveRecoveryParents(edit); err != nil {
			return nil, err
		}
		if edit.Value == nil || edit.Value.Material.Blob == nil {
			continue
		}
		ref := edit.Value.Material.Blob
		next, err := epoch.copyBlobBetween(ctx, stash, staging, w.epoch, ref)
		if err != nil {
			return nil, err
		}
		edit.Value.Material = artifact.Material{Blob: next}
	}
	return changes, nil
}

// InspectRecovery distinguishes readable late work from a header whose
// history has not been granted. Preview never transfers file contents.
func (w *Workspace) InspectRecovery(ctx context.Context, device artifact.Digest, identity agefile.Identity, id artifact.Digest) error {
	return w.readOutsideCut(ctx, w.repo.Store, device, identity, id, verification{metadataOnly: true})
}

func (w *Workspace) verifiedRecovery(ctx context.Context, from storage.Store, device artifact.Digest, identity agefile.Identity, id artifact.Digest) (*Epoch, *artifact.Changes, error) {
	header, epoch, err := w.historicalCommit(ctx, from, device, identity, id)
	if err != nil {
		return nil, nil, err
	}
	changes, err := epoch.readChanges(ctx, from, header, verification{})
	if err != nil {
		return nil, nil, err
	}
	return epoch, changes, nil
}

func (w *Workspace) resolveRecoveryParents(edit *artifact.Change) error {
	for j, parent := range edit.Observed {
		replaced, err := w.register.ResolveParent(parent)
		if err != nil {
			return err
		}
		edit.Observed[j] = replaced
	}
	slices.SortFunc(edit.Observed, artifact.CompareVersions)
	return nil
}
