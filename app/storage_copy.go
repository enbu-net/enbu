package app

import (
	"bytes"
	"context"

	"github.com/enbu-net/enbu/pkg/apperr"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// compactedIn returns the revisions the Control in target lists as removed
// by a compaction there. A device that follows a move late copies what the
// new storage lacks, and must not bring those back: that would undo a purge.
func (a *App) compactedIn(ctx context.Context, s *session, target storage.Store) (map[migrationRef]bool, error) {
	view, err := a.Limits.Protocol.LoadControlWith(ctx, target, a.Memory.controlMemo(), s.workspace, digest.Digest(s.cfg.ControlGenesis), nil)
	if err != nil {
		return nil, wspError(err)
	}
	out := map[migrationRef]bool{}
	for _, head := range view.Heads {
		for _, set := range head.Compactions {
			records, err := wsp.LoadCompactions(ctx, target, head, s.workspace, set.Resource)
			if err != nil {
				return nil, storageError(err)
			}
			for _, r := range records {
				for _, rev := range r.Removed {
					out[migrationRef{storage.KindState, r.Scope(), rev}] = true
				}
			}
		}
	}
	return out, nil
}

// checkCopied reads object back from target and checks its head and payload.
func checkCopied(ctx context.Context, target storage.Store, object storage.Object) error {
	got, err := target.FetchHead(ctx, object.Kind, object.Scope, object.Rev)
	if err != nil {
		return storageError(err)
	}
	if !bytes.Equal(got, object.Head) {
		return storageError(storage.ErrCorrupt)
	}
	if object.Kind != storage.KindState && object.Kind != storage.KindKeys {
		return nil
	}
	got, err = storage.ReadPayload(ctx, target, object.Kind, object.Scope, object.Rev, storage.MaxPayloadBytes)
	if err != nil {
		return storageError(err)
	}
	if !bytes.Equal(got, object.Payload) {
		return storageError(storage.ErrCorrupt)
	}
	return nil
}

// holdDevice gives s this device's keys when it holds none yet, as a session
// following a move does before it opens fully: listing what to copy asks the
// policy about this device. A device with no identity here keeps none.
func (a *App) holdDevice(ctx context.Context, s *session) error {
	if s.signer != nil {
		return nil
	}
	d, err := loadDevice(ctx, a.Identities, s.workspace)
	if apperr.Is(err, apperr.CodeNotInitialized) {
		return nil
	}
	if err != nil {
		return err
	}
	s.id, s.signer = d.Identity, d.Signer
	return nil
}
