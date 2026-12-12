package repository

import (
	"context"
	"maps"
	"slices"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
)

// Branch returns a detached snapshot for review.
func (c *Controls) Branch(id artifact.Digest) (*Control, error) {
	v := c.records[id]
	if v == nil {
		return nil, artifact.ErrAuthority
	}
	raw, err := artifact.EncodeBounded(&v.control, maxManagementBytes)
	if err != nil {
		return nil, err
	}
	var out Control
	if err := artifact.DecodeBounded(raw, &out, maxManagementBytes); err != nil {
		return nil, err
	}
	return &out, nil
}

// ResolveControls uses the explicitly selected branch's membership, policy
// and grants. A fresh cut covers the causal union of all reviewed branches.
// Each parent's policy must allow the complete transition.
func (r *Repository) ResolveControls(ctx context.Context, c *Controls, scope artifact.ID, selected artifact.Digest, reviewed []artifact.Digest, manager signing.Signer, identity agefile.Identity) (artifact.Digest, error) {
	heads := c.Heads()
	if len(heads) < 2 || !slices.Equal(heads, reviewed) || !slices.Contains(heads, selected) {
		return artifact.Digest{}, artifact.ErrControlFork
	}
	device, err := authorID(manager.Public())
	if err != nil {
		return artifact.Digest{}, err
	}
	merged := &Workspace{repo: r, controls: c.withHead(selected), values: map[artifact.Version]*artifact.Artifact{}, sources: map[artifact.Version]*Epoch{}}
	union := newUnion()
	for _, id := range heads {
		branch := c.withHead(id)
		epoch, err := r.OpenEpoch(ctx, branch, scope, device, identity)
		if err != nil {
			return artifact.Digest{}, err
		}
		w, pending, err := r.OpenWorkspace(ctx, branch, epoch)
		if err != nil {
			return artifact.Digest{}, err
		}
		if len(pending) != 0 {
			return artifact.Digest{}, artifact.ErrDependency
		}
		if id == selected {
			merged.epoch = epoch
		}
		if err := union.include(w, merged); err != nil {
			return artifact.Digest{}, err
		}
	}
	if err := union.finish(merged); err != nil {
		return artifact.Digest{}, err
	}
	next, err := merged.nextControl()
	if err != nil {
		return artifact.Digest{}, err
	}
	next.Parents = heads
	return merged.rotate(ctx, manager, identity, next, nil)
}

type branchUnion struct {
	receipts map[artifact.Version]artifact.Receipt
	proofs   map[artifact.Digest]artifact.Digest
}

func newUnion() *branchUnion {
	return &branchUnion{receipts: map[artifact.Version]artifact.Receipt{}, proofs: map[artifact.Digest]artifact.Digest{}}
}

func (u *branchUnion) include(from, to *Workspace) error {
	for _, p := range from.Proofs() {
		if prior, ok := u.proofs[p.Commit]; ok && prior != p.Shape {
			return artifact.ErrIncompleteCut
		}
		u.proofs[p.Commit] = p.Shape
	}
	for _, r := range from.register.Receipts() {
		u.receipts[r.Version] = r
	}

	for version, value := range from.values {
		if prior, seen := to.values[version]; seen && !artifact.Equivalent(prior, value) {
			return artifact.ErrInvalid
		}
		to.values[version] = value
		to.sources[version] = from.epoch
	}
	return nil
}

func (u *branchUnion) finish(w *Workspace) error {
	reg, err := artifact.ReplayReceipts(slices.Collect(maps.Values(u.receipts)))
	if err != nil {
		return err
	}
	for _, a := range reg.IDs() {
		for _, v := range reg.Heads(a) {
			if _, ok := w.values[v]; !ok {
				return artifact.ErrDependency
			}
		}
	}

	w.register = &reg
	return nil
}
