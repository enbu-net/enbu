package repository

import (
	"context"
	"slices"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
)

// Admit adds the verified device to this unlabelled scope as a member, with
// current candidates re-encrypted under a fresh epoch.
func (w *Workspace) Admit(ctx context.Context, manager signing.Signer, identity agefile.Identity, member *Principal) (artifact.Digest, error) {
	next, err := w.nextControl()
	if err != nil {
		return artifact.Digest{}, err
	}
	if member == nil || next.principal(member.Device) != nil {
		return artifact.Digest{}, artifact.ErrInvalid
	}
	next.Members = append(next.Members, *member)
	slices.SortFunc(next.Members, func(a, b Principal) int { return artifact.CompareDigest(a.Device, b.Device) })
	next.Bindings = append(next.Bindings, Binding{Device: member.Device, Role: "member"})
	slices.SortFunc(next.Bindings, compareBinding)
	return w.rotate(ctx, manager, identity, next, nil)
}

// Remove cuts off future writes under the removed device's known keys.
func (w *Workspace) Remove(ctx context.Context, manager signing.Signer, identity agefile.Identity, device artifact.Digest) (artifact.Digest, error) {
	next, err := w.nextControl()
	if err != nil {
		return artifact.Digest{}, err
	}
	if next.principal(device) == nil {
		return artifact.Digest{}, artifact.ErrInvalid
	}
	next.Members = slices.DeleteFunc(next.Members, func(p Principal) bool { return p.Device == device })
	next.Bindings = slices.DeleteFunc(next.Bindings, func(b Binding) bool { return b.Device == device })
	// Removal does not wait for pending Commits. One of them may never
	// resolve: a writer can observe a version that never existed, or publish
	// a Commit whose objects are absent, and storage cannot tell that apart
	// from a slow listing. A Commit left out of the cut is handled like any
	// other Commit outside a cut: the removed device's is never accepted, and
	// another writer's own device keeps it for recovery.
	return w.cut(ctx, manager, identity, next, nil, true)
}

func (w *Workspace) nextControl() (*Control, error) {
	c := w.controls.Head.control
	if len(c.Spaces) != 1 {
		return nil, artifact.ErrInvalid
	}
	c.Parents = []artifact.Digest{w.controls.Head.id}
	c.Members = slices.Clone(c.Members)
	c.Bindings = slices.Clone(c.Bindings)
	c.Spaces = slices.Clone(c.Spaces)
	return &c, nil
}

func (w *Workspace) rotate(ctx context.Context, manager signing.Signer, identity agefile.Identity, next *Control, retired []RetiredObject) (artifact.Digest, error) {
	return w.cut(ctx, manager, identity, next, retired, false)
}

// cut publishes next under a fresh epoch. Unless leavePending is set, a view
// with pending Commits is refused: a cut replaces the live baseline, and a
// usable partial view is not complete enough to carry it forward.
func (w *Workspace) cut(ctx context.Context, manager signing.Signer, identity agefile.Identity, next *Control, retired []RetiredObject, leavePending bool) (artifact.Digest, error) {
	if w.incompleteReplay && !leavePending {
		return artifact.Digest{}, artifact.ErrDependency
	}
	if err := checkCutRoom(w.register.ReceiptCount()); err != nil {
		return artifact.Digest{}, err
	}
	parents, err := w.controls.mutationParents(w.epoch.Scope, next)
	if err != nil {
		return artifact.Digest{}, err
	}
	principal, err := authorID(manager.Public())
	if err != nil {
		return artifact.Digest{}, err
	}
	if _, err := w.controls.Head.Writer(w.epoch.Scope, principal); err != nil {
		return artifact.Digest{}, err
	}
	own := next.principal(principal)
	if own == nil {
		return artifact.Digest{}, artifact.ErrAuthority
	}
	next.Author = principal
	stub := artifact.Digest{1}
	if stub == next.Spaces[0].Keys {
		stub[0]++
	}
	next.Spaces[0].Keys = stub
	next.Spaces[0].Checkpoint = &stub
	v, err := evaluateControl(ctx, artifact.Digest{}, next, own, parents)
	if err != nil {
		return artifact.Digest{}, err
	}
	plan, _, err := v.keyPlan(w.epoch.Scope)
	if err != nil {
		return artifact.Digest{}, err
	}
	keyWire, keyID, err := plan.Rotate(manager)
	if err != nil {
		return artifact.Digest{}, err
	}
	epoch, err := plan.Open(keyWire, keyID, manager.Public(), principal, identity)
	if err != nil {
		return artifact.Digest{}, err
	}
	if err := publishManagement(ctx, w.repo.controlOutput(), storage.ArtifactKeys, keyID, keyWire); err != nil {
		return artifact.Digest{}, err
	}
	return w.completeCut(ctx, manager, next, epoch, retired)
}

func (w *Workspace) completeCut(ctx context.Context, manager signing.Signer, next *Control, epoch *Epoch, retired []RetiredObject) (artifact.Digest, error) {
	checkpoint := Checkpoint{Parents: next.Parents, Previous: w.controls.Head.control.Spaces[0].Checkpoint}
	var candidates []artifact.Candidate
	for _, item := range w.register.IDs() {
		for _, version := range w.register.Heads(item) {
			value := artifact.Candidate{Version: version, Value: w.values[version]}
			source := w.epoch
			if w.sources[version] != nil {
				source = w.sources[version]
			}
			c, err := source.rekeyCandidate(ctx, w.repo.Store, w.repo.controlOutput(), epoch, &value)
			if err != nil {
				return artifact.Digest{}, err
			}
			candidates = append(candidates, *c)
		}
	}
	slices.SortFunc(candidates, func(a, b artifact.Candidate) int { return artifact.CompareVersions(a.Version, b.Version) })
	if err := epoch.prepareCut(ctx, w.repo.controlOutput(), &checkpoint, w.register.Receipts(), candidates, retired); err != nil {
		return artifact.Digest{}, err
	}
	frame, id, err := checkpoint.Sign(manager)
	if err != nil {
		return artifact.Digest{}, err
	}
	if err := w.repo.controlOutput().Publish(ctx, storage.Object{Kind: storage.ArtifactCheckpoint, Rev: address(id), Head: frame}); err != nil {
		return artifact.Digest{}, err
	}
	next.Spaces[0].Keys, next.Spaces[0].Checkpoint = epoch.Keys, &id
	return w.publishControl(ctx, manager, next)
}

func (w *Workspace) publishControl(ctx context.Context, manager signing.Signer, next *Control) (artifact.Digest, error) {
	parents, err := w.controls.mutationParents(w.epoch.Scope, next)
	if err != nil {
		return artifact.Digest{}, err
	}
	frame, id, err := next.Sign(manager)
	if err != nil {
		return artifact.Digest{}, err
	}
	if _, err := VerifyControl(ctx, frame, id, w.repo.Genesis, parents); err != nil {
		return artifact.Digest{}, err
	}
	return id, publishManagement(ctx, w.repo.controlOutput(), storage.ArtifactControl, id, frame)
}

// Current management operations can rotate only the workspace's single
// scope. Historical Controls may describe more; this restriction is on
// preparing and publishing a new Control, not on verification of history.
func (c *Controls) mutationParents(scope artifact.ID, next *Control) ([]*VerifiedControl, error) {
	if len(next.Spaces) != 1 || next.Spaces[0].Scope != scope {
		return nil, artifact.ErrInvalid
	}
	parents := make([]*VerifiedControl, 0, len(next.Parents))
	for _, ref := range next.Parents {
		parent := c.records[ref]
		if parent == nil {
			return nil, artifact.ErrAuthority
		}
		if len(parent.control.Spaces) != 1 || parent.control.Spaces[0].Scope != scope {
			return nil, artifact.ErrInvalid
		}
		parents = append(parents, parent)
	}
	return parents, nil
}
