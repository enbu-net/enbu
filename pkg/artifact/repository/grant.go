package repository

import (
	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
)

const historyKind = "enbu.history"

type historyGrant struct {
	_         struct{} `cbor:",toarray"`
	Kind      string
	Version   uint64
	Workspace artifact.ID
	Scope     artifact.ID
	Keys      artifact.Digest
	Control   artifact.Digest
	Author    artifact.Digest
	Wrap      wrap
}

// GrantHistory prepares a grant for exactly this earlier epoch. Activation
// requires a verified child Control approving the grant digest for this device.
func (e *Epoch) GrantHistory(control artifact.Digest, reader Reader, manager signing.Signer) ([]byte, artifact.Digest, error) {
	id, err := authorID(manager.Public())
	if err != nil {
		return nil, artifact.Digest{}, err
	}
	key, ok := e.Identity.(*agefile.HybridIdentity)
	if !ok || key == nil || key.Recipient().String() != e.Recipient {
		return nil, artifact.Digest{}, artifact.ErrInvalid
	}
	b := wrappedKey{Kind: readerKind, Version: wireVersion, Workspace: e.Workspace, Scope: e.Scope, Epoch: e.Generation, Identity: key.String()}
	w, err := b.forReader(reader)
	if err != nil {
		return nil, artifact.Digest{}, err
	}
	g := historyGrant{Kind: historyKind, Version: wireVersion, Workspace: e.Workspace, Scope: e.Scope, Keys: e.Keys, Control: control, Author: id, Wrap: w}
	return signStatement(manager, &g)
}

// OpenHistory opens an administrator-approved grant. The caller derives the
// target epoch descriptor, approving Control's parent, grant ID and manager
// from verified Control and Keys records.
func (e *Epoch) OpenHistory(frame []byte, id, control, device artifact.Digest, manager signing.PublicKey, identity agefile.Identity) (*Epoch, error) {
	var g historyGrant
	if err := verifyStatement(frame, id, manager, &g); err != nil {
		return nil, err
	}
	author, err := authorID(manager)
	if err != nil {
		return nil, err
	}
	if g.Kind != historyKind || g.Version != wireVersion || g.Workspace != e.Workspace || g.Scope != e.Scope || g.Keys != e.Keys || g.Control != control || g.Author != author || g.Wrap.Device != device {
		return nil, artifact.ErrInvalid
	}
	return openWrapped(g.Wrap.File, e, device, identity)
}
