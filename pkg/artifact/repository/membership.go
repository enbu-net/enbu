package repository

import (
	"bytes"
	"context"
	"slices"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
)

// Admit adds the verified device to this unlabelled scope as a member, with
// current candidates re-encrypted under a fresh epoch.
func (w *Workspace) Admit(ctx context.Context, manager signing.Signer, identity agefile.Identity, member *Principal) (artifact.Digest, error) {
	return w.admit(ctx, manager, identity, member, "member", nil)
}

const (
	ScopedViewerRole = "viewer"
	ScopedEditorRole = "editor"
)

// AdmitScoped adds one scoped binding and the new reader's key in the same
// Control. A custom policy can attach broader rights to role names, so this
// form is restricted to the built-in policy. The approving signer must already
// be a reader; rotate also requires a writer authorized for the change.
func (w *Workspace) AdmitScoped(ctx context.Context, manager signing.Signer, identity agefile.Identity, member *Principal, scope artifact.ID, role string) (artifact.Digest, error) {
	if scope != w.epoch.Scope || role != ScopedViewerRole && role != ScopedEditorRole {
		return artifact.Digest{}, artifact.ErrInvalid
	}
	head := w.controls.Head
	if !bytes.Equal(head.control.Policy, policy.DefaultSource()) {
		return artifact.Digest{}, artifact.ErrAuthority
	}
	author, err := authorID(manager.Public())
	if err != nil {
		return artifact.Digest{}, err
	}
	if !head.decision.Allowed(deviceName(author), policy.EnvRead, policy.Target{Env: scopeName(scope)}) {
		return artifact.Digest{}, artifact.ErrAuthority
	}
	return w.admit(ctx, manager, identity, member, role, &scope)
}

func (w *Workspace) admit(ctx context.Context, manager signing.Signer, identity agefile.Identity, member *Principal, role string, scope *artifact.ID) (artifact.Digest, error) {
	next, err := w.nextControl()
	if err != nil {
		return artifact.Digest{}, err
	}
	if member == nil || next.principal(member.Device) != nil {
		return artifact.Digest{}, artifact.ErrInvalid
	}
	next.Members = append(next.Members, *member)
	slices.SortFunc(next.Members, func(a, b Principal) int { return artifact.CompareDigest(a.Device, b.Device) })
	next.Bindings = append(next.Bindings, Binding{Device: member.Device, Role: role, Scope: scope})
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
	return w.rotate(ctx, manager, identity, next, nil)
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
	v, err := evaluateControl(ctx, artifact.Digest{}, next)
	if err != nil {
		return artifact.Digest{}, err
	}
	stub := artifact.Digest{1}
	if stub == next.Spaces[0].Keys {
		stub[0]++
	}
	next.Spaces[0].Keys = stub
	next.Spaces[0].Checkpoint = &stub
	v.control = *next
	for _, id := range next.Parents {
		if err := w.controls.records[id].authorize(ctx, v, own); err != nil {
			return artifact.Digest{}, err
		}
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
	frame, id, err := next.Sign(manager)
	if err != nil {
		return artifact.Digest{}, err
	}
	parents := make([]*VerifiedControl, 0, len(next.Parents))
	for _, ref := range next.Parents {
		parents = append(parents, w.controls.records[ref])
	}
	if _, err := VerifyControl(ctx, frame, id, w.repo.Genesis, parents); err != nil {
		return artifact.Digest{}, err
	}
	return id, publishManagement(ctx, w.repo.controlOutput(), storage.ArtifactControl, id, frame)
}
