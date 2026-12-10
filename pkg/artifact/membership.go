package artifact

import (
	"context"
	"slices"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
)

// Admit adds the verified device to this unlabelled scope as a member, with
// current candidates re-encrypted under a fresh epoch.
func (w *Workspace) Admit(ctx context.Context, manager signing.Signer, identity agefile.Identity, member *Principal) (Digest, error) {
	next, err := w.nextControl()
	if err != nil {
		return Digest{}, err
	}
	if member == nil || next.principal(member.Device) != nil {
		return Digest{}, ErrInvalid
	}
	next.Members = append(next.Members, *member)
	slices.SortFunc(next.Members, func(a, b Principal) int { return compareDigest(a.Device, b.Device) })
	next.Bindings = append(next.Bindings, Binding{Device: member.Device, Role: "member"})
	slices.SortFunc(next.Bindings, compareBinding)
	return w.rotate(ctx, manager, identity, next, nil)
}

// Remove cuts off future writes under the removed device's known keys.
func (w *Workspace) Remove(ctx context.Context, manager signing.Signer, identity agefile.Identity, device Digest) (Digest, error) {
	next, err := w.nextControl()
	if err != nil {
		return Digest{}, err
	}
	if next.principal(device) == nil {
		return Digest{}, ErrInvalid
	}
	next.Members = slices.DeleteFunc(next.Members, func(p Principal) bool { return p.Device == device })
	next.Bindings = slices.DeleteFunc(next.Bindings, func(b Binding) bool { return b.Device == device })
	return w.rotate(ctx, manager, identity, next, nil)
}

func (w *Workspace) nextControl() (*Control, error) {
	c := w.controls.Head.control
	if len(c.Spaces) != 1 {
		return nil, ErrInvalid
	}
	c.Parents = []Digest{w.controls.Head.id}
	c.Members = slices.Clone(c.Members)
	c.Bindings = slices.Clone(c.Bindings)
	c.Spaces = slices.Clone(c.Spaces)
	return &c, nil
}

func (w *Workspace) rotate(ctx context.Context, manager signing.Signer, identity agefile.Identity, next *Control, retired []RetiredObject) (Digest, error) {
	principal, err := authorID(manager.Public())
	if err != nil {
		return Digest{}, err
	}
	if _, err := w.controls.Head.Writer(w.epoch.Scope, principal); err != nil {
		return Digest{}, err
	}
	own := next.principal(principal)
	if own == nil {
		return Digest{}, ErrAuthority
	}
	next.Author = principal
	v, err := evaluateControl(ctx, Digest{}, next)
	if err != nil {
		return Digest{}, err
	}
	stub := Digest{1}
	if stub == next.Spaces[0].Keys {
		stub[0]++
	}
	next.Spaces[0].Keys = stub
	next.Spaces[0].Checkpoint = &stub
	v.control = *next
	if err := w.controls.Head.authorize(ctx, v, own); err != nil {
		return Digest{}, err
	}
	plan, _, err := w.controls.keyPlan(v, w.epoch.Scope)
	if err != nil {
		return Digest{}, err
	}
	keyWire, keyID, err := plan.Rotate(manager)
	if err != nil {
		return Digest{}, err
	}
	epoch, err := plan.Open(keyWire, keyID, manager.Public(), principal, identity)
	if err != nil {
		return Digest{}, err
	}
	if err := w.repo.Store.Publish(ctx, storage.Object{Kind: storage.ArtifactKeys, Rev: address(keyID), Head: keyWire}); err != nil {
		return Digest{}, err
	}
	return w.completeCut(ctx, manager, next, epoch, retired)
}

func (w *Workspace) completeCut(ctx context.Context, manager signing.Signer, next *Control, epoch *Epoch, retired []RetiredObject) (Digest, error) {
	checkpoint := Checkpoint{Parents: next.Parents, Previous: w.controls.Head.control.Spaces[0].Checkpoint}
	var candidates []Candidate
	for artifact, live := range w.register.live {
		for commit := range live {
			version := Version{Commit: commit, Artifact: artifact}
			value := Candidate{Version: version, Value: w.values[version]}
			c, err := w.epoch.RekeyCandidate(ctx, w.repo.Store, epoch, &value)
			if err != nil {
				return Digest{}, err
			}
			candidates = append(candidates, *c)
		}
	}
	slices.SortFunc(candidates, func(a, b Candidate) int { return compareVersions(a.Version, b.Version) })
	receipts := make([]Receipt, 0, len(w.register.observed))
	for v, parents := range w.register.observed {
		receipts = append(receipts, Receipt{Version: v, Observed: parents})
	}
	slices.SortFunc(receipts, func(a, b Receipt) int { return compareVersions(a.Version, b.Version) })
	if err := epoch.prepareCut(ctx, w.repo.Store, &checkpoint, receipts, candidates, retired); err != nil {
		return Digest{}, err
	}
	frame, id, err := checkpoint.Sign(manager)
	if err != nil {
		return Digest{}, err
	}
	if err := w.repo.Store.Publish(ctx, storage.Object{Kind: storage.ArtifactCheckpoint, Rev: address(id), Head: frame}); err != nil {
		return Digest{}, err
	}
	next.Spaces[0].Keys, next.Spaces[0].Checkpoint = epoch.Keys, &id
	return w.publishControl(ctx, manager, next)
}

func compareVersions(a, b Version) int {
	if order := compareDigest(a.Commit, b.Commit); order != 0 {
		return order
	}
	return slices.Compare(a.Artifact[:], b.Artifact[:])
}

func (w *Workspace) publishControl(ctx context.Context, manager signing.Signer, next *Control) (Digest, error) {
	frame, id, err := next.Sign(manager)
	if err != nil {
		return Digest{}, err
	}
	if _, err := VerifyControl(ctx, frame, id, w.repo.Genesis, []*VerifiedControl{w.controls.Head}); err != nil {
		return Digest{}, err
	}
	return id, w.repo.Store.Publish(ctx, storage.Object{Kind: storage.ArtifactControl, Rev: address(id), Head: frame})
}
