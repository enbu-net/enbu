package artifact

import (
	"context"
	"io"
	"slices"

	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
)

const checkpointKind = "enbu.checkpoint"

type Checkpoint struct {
	_         struct{} `cbor:",toarray"`
	Kind      string
	Version   uint64
	Workspace ID
	Scope     ID
	Parents   []Digest
	Previous  *Digest
	Author    Digest
	Keys      Digest
	Baseline  Digest
	Inventory Digest
}

type InventoryEntry struct {
	_        struct{} `cbor:",toarray"`
	Version  *Version
	Observed []Version
	Retired  *RetiredObject
}

func (c *Checkpoint) Sign(signer signing.Signer) ([]byte, Digest, error) {
	author, err := authorID(signer.Public())
	if err != nil {
		return nil, Digest{}, err
	}
	body := *c
	body.Kind, body.Version, body.Author = checkpointKind, 2, author
	if !body.valid() {
		return nil, Digest{}, ErrInvalid
	}
	return signStatement(signer, &body)
}

func (c *Checkpoint) valid() bool {
	return c.Kind == checkpointKind && c.Version == 2 && len(c.Parents) > 0 && uniqueDigests(c.Parents) &&
		c.Keys != (Digest{}) && c.Baseline != (Digest{}) && c.Inventory != (Digest{})
}

func VerifyCheckpoint(frame []byte, id Digest, manager signing.PublicKey) (*Checkpoint, error) {
	var c Checkpoint
	if err := verifyStatement(frame, id, manager, &c); err != nil {
		return nil, err
	}
	author, err := authorID(manager)
	if err != nil {
		return nil, err
	}
	if c.Author != author || !c.valid() {
		return nil, ErrInvalid
	}
	return &c, nil
}

// PrepareCut writes authenticated page trees before the Checkpoint referring
// to them. The caller publishes the signed checkpoint and activating Control
// only after preparing and verifying every scope in the transition.
func (e *Epoch) PrepareCut(ctx context.Context, s storage.Store, c *Checkpoint, receipts []Receipt, candidates []Candidate) error {
	return e.prepareCut(ctx, s, c, receipts, candidates, nil)
}

func (e *Epoch) prepareCut(ctx context.Context, s storage.Store, c *Checkpoint, receipts []Receipt, candidates []Candidate, retired []RetiredObject) error {
	var r Register
	if err := r.RestoreBaseline(receipts, candidates); err != nil {
		return err
	}
	if err := e.verifyCandidates(ctx, s, candidates); err != nil {
		return err
	}
	inventory := make([]InventoryEntry, 0, len(receipts)+len(retired))
	for _, r := range receipts {
		inventory = append(inventory, InventoryEntry{Version: &r.Version, Observed: r.Observed})
	}
	for i := range retired {
		inventory = append(inventory, InventoryEntry{Retired: &retired[i], Observed: []Version{}})
	}

	ref, err := writePages(ctx, e, s, storage.ArtifactBaseline, candidates)
	if err != nil {
		return err
	}
	index, err := writePages(ctx, e, s, storage.ArtifactInventory, inventory)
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
func (e *Epoch) ReadCut(ctx context.Context, s storage.Store, c *Checkpoint, pinned *Register) (*Register, []Candidate, []Digest, error) {
	if c == nil || c.Workspace != e.Workspace || c.Scope != e.Scope || c.Keys != e.Keys {
		return nil, nil, nil, ErrAuthority
	}
	candidates, err := readPages[Candidate](ctx, e, s, storage.ArtifactBaseline, c.Baseline)
	if err != nil {
		return nil, nil, nil, err
	}
	entries, err := readPages[InventoryEntry](ctx, e, s, storage.ArtifactInventory, c.Inventory)
	if err != nil {
		return nil, nil, nil, err
	}
	receipts := make([]Receipt, 0, len(entries))
	for _, entry := range entries {
		if !entry.valid() {
			return nil, nil, nil, ErrInvalid
		}
		if entry.Version != nil {
			receipts = append(receipts, Receipt{Version: *entry.Version, Observed: entry.Observed})
		}
	}
	next, pending, err := pinned.PlanBaseline(receipts, candidates)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := e.verifyCandidates(ctx, s, candidates); err != nil {
		return nil, nil, nil, err
	}
	return next, candidates, pending, nil
}

func (e *Epoch) verifyCandidates(ctx context.Context, s storage.Store, candidates []Candidate) error {
	for i := range candidates {
		v := candidates[i].Value
		if v != nil && v.Material.Blob != nil {
			if err := e.LoadBlob(ctx, s, v.Material.Blob, io.Discard); err != nil {
				return err
			}
		}
	}
	return nil
}

func (v *VerifiedControl) VerifyCut(scope ID, frame []byte, id Digest, manager signing.PublicKey) (*Checkpoint, error) {
	s := v.control.space(scope)
	if s == nil || s.Checkpoint == nil || *s.Checkpoint != id {
		return nil, ErrAuthority
	}
	c, err := VerifyCheckpoint(frame, id, manager)
	if err != nil {
		return nil, err
	}
	if c.Workspace != v.control.Workspace || c.Scope != scope || c.Keys != s.Keys || c.Author != v.control.Author || !slices.Equal(c.Parents, v.control.Parents) {
		return nil, ErrAuthority
	}
	return c, nil
}
