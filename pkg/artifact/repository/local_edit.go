package repository

import (
	"context"
	"io"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
)

// A spool keeps the original encrypted wrap for this device only. It never
// needs a live repository or a second copy of large file contents to export
// this device's own unpublished edit.
type localEdit struct {
	_          struct{} `cbor:",toarray"`
	Workspace  artifact.ID
	Scope      artifact.ID
	Generation artifact.ID
	Keys       artifact.Digest
	Recipient  string
	Wrap       []byte
}

func (w *Workspace) LocalEdit() ([]byte, error) {
	e := w.epoch
	if len(e.localWrap) == 0 {
		return nil, artifact.ErrDependency
	}
	return artifact.EncodeFrame(&localEdit{Workspace: e.Workspace, Scope: e.Scope, Generation: e.Generation, Keys: e.Keys, Recipient: e.Recipient, Wrap: e.localWrap})
}

func ExportLocal(ctx context.Context, spool storage.Store, raw []byte, v artifact.Version, signer signing.PublicKey, device agefile.Identity, dst io.Writer) error {
	var info localEdit
	if err := artifact.DecodeFrame(raw, &info); err != nil {
		return err
	}
	frame, err := spool.FetchHead(ctx, storage.ArtifactCommit, "", address(v.Commit))
	if err != nil {
		return err
	}
	c, err := VerifyCommit(frame, v.Commit, info.Workspace, info.Scope, signer)
	if err != nil {
		return err
	}
	if c.Keys != info.Keys {
		return artifact.ErrInvalid
	}
	target := Epoch{Workspace: info.Workspace, Scope: info.Scope, Generation: info.Generation, Keys: info.Keys, Recipient: info.Recipient}
	epoch, err := openWrapped(info.Wrap, &target, c.Author, device)
	if err != nil {
		return err
	}
	changes, err := epoch.readChanges(ctx, spool, c, verification{metadataOnly: true})
	if err != nil {
		return err
	}
	for i := range changes.Edits {
		item := &changes.Edits[i]
		if item.Artifact == v.Artifact && item.Value != nil {
			return epoch.writeMaterial(ctx, spool, item.Value.Material, dst)
		}
	}
	return storage.ErrNotFound
}
