package repository

import (
	"context"
	"errors"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
)

// A prior cut may have left the original Commit intact. Only consider
// accepted IDs, never a late branch or an object discovered by listing alone.
// An earlier deletion can already have removed an entire record.
func (w *Workspace) inventory(ctx context.Context, record objectSet, device artifact.Digest, identity agefile.Identity) error {
	epochs := map[artifact.Digest]*Epoch{w.epoch.Keys: w.epoch}
	for id := range w.register.Commits() {
		_, header, err := w.verifiedHeader(ctx, w.repo.Store, id)
		if errors.Is(err, storage.ErrNotFound) && !w.current[id] {
			continue
		}
		if err != nil {
			return err
		}
		key := header.Keys
		epoch, known := epochs[key]
		if !known {
			epoch, err = w.historicalEpoch(ctx, device, key, identity)
			if err != nil && !errors.Is(err, artifact.ErrAuthority) {
				return err
			}
			epochs[key] = epoch
		}
		if epoch == nil {
			continue
		}
		record.add(storage.ArtifactCommit, id)
		if _, err := epoch.readChanges(ctx, w.repo.Store, header, verification{objects: record}); err != nil {
			return err
		}
	}
	return nil
}
