package repository

import (
	"context"
	"io"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
)

const checkpointKind = "enbu.checkpoint"

type Checkpoint struct {
	_          struct{} `cbor:",toarray"`
	Kind       string
	Version    uint64
	Workspace  artifact.ID
	Scope      artifact.ID
	Parents    []artifact.Digest
	Previous   *artifact.Digest
	Author     artifact.Digest
	Keys       artifact.Digest
	Baseline   artifact.Digest
	Inventory  artifact.Digest
	Retirement *artifact.Digest
}

func (c *Checkpoint) Sign(signer signing.Signer) ([]byte, artifact.Digest, error) {
	author, err := authorID(signer.Public())
	if err != nil {
		return nil, artifact.Digest{}, err
	}
	body := *c
	body.Kind, body.Version, body.Author = checkpointKind, wireVersion, author
	if !body.valid() {
		return nil, artifact.Digest{}, artifact.ErrInvalid
	}
	return signStatement(signer, &body)
}

func (c *Checkpoint) valid() bool {
	return c.Kind == checkpointKind && c.Version == wireVersion && len(c.Parents) > 0 && artifact.UniqueDigests(c.Parents) &&
		c.Keys != (artifact.Digest{}) && c.Baseline != (artifact.Digest{}) && c.Inventory != (artifact.Digest{})
}

func VerifyCheckpoint(frame []byte, id artifact.Digest, manager signing.PublicKey) (*Checkpoint, error) {
	var c Checkpoint
	if err := verifyStatement(frame, id, manager, &c); err != nil {
		return nil, err
	}
	author, err := authorID(manager)
	if err != nil {
		return nil, err
	}
	if c.Author != author || !c.valid() {
		return nil, artifact.ErrInvalid
	}
	return &c, nil
}

// PrepareCut writes authenticated page trees before the Checkpoint referring
// to them. The caller publishes the signed checkpoint and activating Control
// only after preparing and verifying every scope in the transition.
func (e *Epoch) PrepareCut(ctx context.Context, s storage.Store, c *Checkpoint, receipts []artifact.Receipt, candidates []artifact.Candidate) error {
	return e.prepareCut(ctx, s, c, receipts, candidates, nil)
}

func (e *Epoch) prepareCut(ctx context.Context, s storage.Store, c *Checkpoint, receipts []artifact.Receipt, candidates []artifact.Candidate, retired []RetiredObject) error {
	var r artifact.Register
	if err := r.RestoreBaseline(receipts, candidates); err != nil {
		return err
	}
	if err := e.verifyCandidates(ctx, s, candidates, nil); err != nil {
		return err
	}
	c.Retirement = nil
	if len(retired) > 0 {
		plan, err := writePages(ctx, e, s, storage.ArtifactRetirement, retired)
		if err != nil {
			return err
		}
		c.Retirement = &plan
	}

	ref, err := writePages(ctx, e, s, storage.ArtifactBaseline, candidates)
	if err != nil {
		return err
	}
	index, err := writePages(ctx, e, s, storage.ArtifactInventory, receipts)
	if err != nil {
		return err
	}
	c.Workspace, c.Scope, c.Keys = e.Workspace, e.Scope, e.Keys
	c.Baseline, c.Inventory = ref, index
	return nil
}

// ReadCut verifies every current candidate's material and reconstructs the
// register before the caller can activate it. Recovery records belong to the
// caller's same transaction as the resulting checkpoint.
func (e *Epoch) ReadCut(ctx context.Context, s storage.Store, c *Checkpoint, pinned *artifact.Register) (*artifact.Register, []artifact.Candidate, []artifact.Digest, error) {
	return e.readCut(ctx, s, c, pinned, verification{})
}

func (e *Epoch) readCut(ctx context.Context, s storage.Store, c *Checkpoint, pinned *artifact.Register, check verification) (*artifact.Register, []artifact.Candidate, []artifact.Digest, error) {
	if c == nil || c.Workspace != e.Workspace || c.Scope != e.Scope || c.Keys != e.Keys {
		return nil, nil, nil, artifact.ErrAuthority
	}
	candidates, err := readPages[artifact.Candidate](ctx, e, s, storage.ArtifactBaseline, c.Baseline)
	if err != nil {
		return nil, nil, nil, err
	}
	receipts, err := readPages[artifact.Receipt](ctx, e, s, storage.ArtifactInventory, c.Inventory)
	if err != nil {
		return nil, nil, nil, err
	}
	next, pending, err := pinned.PlanBaseline(receipts, candidates)
	if err != nil {
		return nil, nil, nil, err
	}
	if !check.metadataOnly {
		if err := e.verifyCandidates(ctx, s, candidates, check.objects); err != nil {
			return nil, nil, nil, err
		}
	}
	return next, candidates, pending, nil
}

func (e *Epoch) verifyCandidates(ctx context.Context, s storage.Store, candidates []artifact.Candidate, objects objectSet) error {
	for i := range candidates {
		v := candidates[i].Value
		if v != nil && v.Material.Blob != nil {
			if err := e.loadBlob(ctx, s, v.Material.Blob, io.Discard, objects); err != nil {
				return err
			}
		}
	}
	return nil
}

func (v *VerifiedControl) VerifyCut(scope artifact.ID, frame []byte, id artifact.Digest, manager signing.PublicKey) (*Checkpoint, error) {
	s := v.control.space(scope)
	if s == nil || s.Checkpoint == nil || *s.Checkpoint != id {
		return nil, artifact.ErrAuthority
	}
	c, err := VerifyCheckpoint(frame, id, manager)
	if err != nil {
		return nil, err
	}
	if c.Workspace != v.control.Workspace || c.Scope != scope || c.Keys != s.Keys || c.Author != v.control.Author || !slices.Equal(c.Parents, v.control.Parents) {
		return nil, artifact.ErrAuthority
	}
	return c, nil
}
