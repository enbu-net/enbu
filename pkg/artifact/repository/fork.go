package repository

import (
	"context"
	"errors"
	"maps"
	"slices"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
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
// and grants. A fresh cut covers the causal union of all reviewed branches,
// without what a device that may not write on the selected one published only
// on another. Each parent's policy must allow the complete transition.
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
	base, err := merged.openBranch(ctx, selected, scope, device, identity)
	if err != nil {
		return artifact.Digest{}, err
	}
	merged.epoch = base.epoch
	union := newUnion()
	if err := union.include(base, merged, nil); err != nil {
		return artifact.Digest{}, err
	}
	for _, id := range heads {
		if id == selected {
			continue
		}
		w, err := merged.openBranch(ctx, id, scope, device, identity)
		if err != nil {
			return artifact.Digest{}, err
		}
		barred, err := w.barredCommits(ctx, base)
		if err != nil {
			return artifact.Digest{}, err
		}
		if err := union.include(w, merged, barred); err != nil {
			return artifact.Digest{}, err
		}
	}
	if err := union.finish(ctx, merged, device, identity); err != nil {
		return artifact.Digest{}, err
	}
	next, err := merged.nextControl()
	if err != nil {
		return artifact.Digest{}, err
	}
	next.Parents = heads
	return merged.rotate(ctx, manager, identity, next, nil)
}

// openBranch loads one head of the fork. A Commit that stays pending blocks
// the resolution unless its author may not write under the selected head:
// such a device could otherwise keep the fork open for good.
func (w *Workspace) openBranch(ctx context.Context, id artifact.Digest, scope artifact.ID, device artifact.Digest, identity agefile.Identity) (*Workspace, error) {
	branch := w.controls.withHead(id)
	epoch, err := w.repo.OpenEpoch(ctx, branch, scope, device, identity)
	if err != nil {
		return nil, err
	}
	view, pending, err := w.repo.OpenWorkspace(ctx, branch, epoch)
	if err != nil {
		return nil, err
	}
	for _, commit := range pending {
		_, header, err := view.verifiedHeader(ctx, w.repo.Store, commit)
		if errors.Is(err, storage.ErrNotFound) {
			return nil, artifact.ErrDependency
		}
		if err != nil {
			return nil, err
		}
		if _, err := w.controls.Head.Writer(scope, header.Author); err == nil {
			return nil, artifact.ErrDependency
		}
	}
	return view, nil
}

// barredCommits returns the Commits of this branch that the selected one does
// not already carry and whose author may not write there. A device removed on
// the selected branch still holds this branch's key, and could publish under
// it until the fork is resolved.
func (w *Workspace) barredCommits(ctx context.Context, selected *Workspace) (map[artifact.Digest]bool, error) {
	origin, err := w.controls.epochOrigin(w.epoch.Scope, w.epoch.Keys)
	if err != nil {
		return nil, err
	}
	barred := map[artifact.Digest]bool{}
	for id := range w.register.Commits() {
		if selected.register.Applied(id) {
			continue
		}
		_, header, err := w.verifiedHeader(ctx, w.repo.Store, id)
		if errors.Is(err, storage.ErrNotFound) && !w.current[id] {
			// Pruned on this branch. Only its last cut still vouches for the
			// Commit, so its author must hold write access in its place.
			if _, err := selected.controls.Head.Writer(w.epoch.Scope, origin.control.Author); err != nil {
				return nil, artifact.ErrDependency
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		if _, err := selected.controls.Head.Writer(w.epoch.Scope, header.Author); err != nil {
			barred[id] = true
		}
	}
	return barred, nil
}

type branchUnion struct {
	receipts map[artifact.Version]artifact.Receipt
	proofs   map[artifact.Digest]artifact.Digest
}

func newUnion() *branchUnion {
	return &branchUnion{receipts: map[artifact.Version]artifact.Receipt{}, proofs: map[artifact.Digest]artifact.Digest{}}
}

// include adds a branch without the barred Commits and the edits based on
// them, which stay outside the new cut like any other late edit.
func (u *branchUnion) include(from, to *Workspace, barred map[artifact.Digest]bool) error {
	for _, p := range from.Proofs() {
		if prior, ok := u.proofs[p.Commit]; ok && prior != p.Shape {
			return artifact.ErrIncompleteCut
		}
		u.proofs[p.Commit] = p.Shape
	}
	for _, r := range from.register.ReceiptsWithout(barred) {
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

func (u *branchUnion) finish(ctx context.Context, w *Workspace, device artifact.Digest, identity agefile.Identity) error {
	reg, err := artifact.ReplayReceipts(slices.Collect(maps.Values(u.receipts)))
	if err != nil {
		return err
	}
	for _, a := range reg.IDs() {
		for _, v := range reg.Heads(a) {
			if _, ok := w.values[v]; ok {
				continue
			}
			if err := w.restoreVersion(ctx, v, device, identity); err != nil {
				return err
			}
		}
	}

	w.register = &reg
	return nil
}

// restoreVersion reads a version from its original Commit. A branch's baseline
// holds only what was live at its cut, so a version that a barred Commit had
// replaced before that cut is live again without a value.
func (w *Workspace) restoreVersion(ctx context.Context, v artifact.Version, device artifact.Digest, identity agefile.Identity) error {
	header, epoch, err := w.historicalCommit(ctx, w.repo.Store, device, identity, v.Commit)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return artifact.ErrDependency
		}
		return err
	}
	changes, err := epoch.readChanges(ctx, w.repo.Store, header, verification{metadataOnly: true})
	if err != nil {
		return err
	}
	for i := range changes.Edits {
		if changes.Edits[i].Artifact == v.Artifact {
			w.values[v], w.sources[v] = changes.Edits[i].Value, epoch
			return nil
		}
	}
	return artifact.ErrInvalid
}
