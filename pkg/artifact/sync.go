package artifact

import (
	"context"
	"crypto/sha512"
	"io"

	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
)

// Publication contains the exact two wire objects to persist before sending.
// Retrying these bytes after an unknown result retains the same Commit ID.
type Publication struct {
	Payload []byte
	Commit  []byte
}

// Prepare checks the material the Commit will reference. A caller must pass the
// Control and signer it authorized for this epoch before preparing a write.
func (e *Epoch) Prepare(ctx context.Context, s storage.Store, control Digest, signer signing.Signer, changes *Changes) (*Publication, error) {
	if changes == nil {
		return nil, ErrInvalid
	}
	raw, err := changes.Encode()
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	if err := e.checkBlobs(ctx, s, changes); err != nil {
		return nil, err
	}
	payload, err := e.seal(storage.ArtifactChanges, changes)
	if err != nil {
		return nil, err
	}
	commit := Commit{Workspace: e.Workspace, Scope: e.Scope, Control: control, Keys: e.Keys, Payload: sha512.Sum384(payload)}
	wire, _, err := commit.Sign(signer)
	if err != nil {
		return nil, err
	}
	return &Publication{Payload: payload, Commit: wire}, nil
}

// Publish makes a Commit discoverable after its encrypted changes are durable.
func (p *Publication) Publish(ctx context.Context, s storage.Store) (Digest, error) {
	id := sha512.Sum384(p.Commit)
	if err := s.Publish(ctx, storage.Object{Kind: storage.ArtifactChanges, Rev: storage.Sum(p.Payload), Head: p.Payload}); err != nil {
		return id, err
	}
	return id, s.Publish(ctx, storage.Object{Kind: storage.ArtifactCommit, Rev: address(id), Head: p.Commit})
}

// Accept verifies all dependencies before applying changes to the scope's
// register. Supply the authorized writer's public key and pinned Control.
func (e *Epoch) Accept(ctx context.Context, s storage.Store, r *Register, id, control Digest, key signing.PublicKey) (*Changes, error) {
	changes, err := e.Inspect(ctx, s, id, control, key)
	if err != nil {
		return nil, err
	}
	if err := e.checkBlobs(ctx, s, changes); err != nil {
		return nil, err
	}
	if err := r.ApplyVerified(id, changes); err != nil {
		return nil, err
	}
	return changes, nil
}

// Inspect verifies the signed Commit and encrypted change metadata without
// reading external material. The result is suitable for status and previews.
// Accept verifies material before advancing the register.
func (e *Epoch) Inspect(ctx context.Context, s storage.Store, id, control Digest, key signing.PublicKey) (*Changes, error) {
	wire, err := s.FetchHead(ctx, storage.ArtifactCommit, "", address(id))
	if err != nil {
		return nil, err
	}
	c, err := VerifyCommit(wire, id, e.Workspace, e.Scope, key)
	if err != nil {
		return nil, err
	}
	if c.Control != control || c.Keys != e.Keys {
		return nil, ErrInvalid
	}
	var changes Changes
	if err := e.get(ctx, s, storage.ArtifactChanges, c.Payload, &changes); err != nil {
		return nil, err
	}
	if err := changes.validate(); err != nil {
		return nil, err
	}
	return &changes, nil
}

func (e *Epoch) checkBlobs(ctx context.Context, s storage.Store, changes *Changes) error {
	for i := range changes.Edits {
		if err := ctx.Err(); err != nil {
			return err
		}
		v := changes.Edits[i].Value
		if v != nil && v.Material.Blob != nil {
			if err := e.LoadBlob(ctx, s, v.Material.Blob, io.Discard); err != nil {
				return err
			}
		}
	}
	return nil
}
