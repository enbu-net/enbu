package repository

import (
	"context"
	"io"
	"slices"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
)

func (w *Workspace) GrantEarlierEpoch(ctx context.Context, manager signing.Signer, identity agefile.Identity, device, keyID artifact.Digest) (artifact.Digest, error) {
	head := w.controls.Head
	member := head.control.principal(device)
	if member == nil || keyID == w.epoch.Keys || !w.controls.canRead(w.epoch.Scope, device) {
		return artifact.Digest{}, artifact.ErrAuthority
	}
	author, err := authorID(manager.Public())
	if err != nil {
		return artifact.Digest{}, err
	}
	if !head.decision.Allowed(deviceName(author), policy.PolicyChange, policy.Target{}) {
		return artifact.Digest{}, artifact.ErrAuthority
	}
	epoch, err := w.historicalEpoch(ctx, author, keyID, identity)
	if err != nil {
		return artifact.Digest{}, err
	}
	raw, grantID, err := epoch.GrantHistory(head.id, Reader{Device: device, Recipient: member.Recipient}, manager)
	if err != nil {
		return artifact.Digest{}, err
	}
	next, err := w.nextControl()
	if err != nil {
		return artifact.Digest{}, err
	}
	next.Grants = slices.Clone(next.Grants)
	next.Grants = append(next.Grants, grantID)
	slices.SortFunc(next.Grants, artifact.CompareDigest)
	if err := w.repo.controlOutput().Publish(ctx, storage.Object{Kind: storage.ArtifactGrant, Rev: address(grantID), Head: raw}); err != nil {
		return artifact.Digest{}, err
	}
	return w.publishControl(ctx, manager, next)
}

func (c *Controls) canRead(scope artifact.ID, device artifact.Digest) bool {
	return c.Head.control.space(scope) != nil && c.Head.decision.Allowed(deviceName(device), policy.EnvRead, policy.Target{Env: scopeName(scope)})
}

// HistoricalExport opens the named Commit's epoch through a device wrap or an
// explicit grant anchored in an accepted Control and stages its exact bytes.
func (w *Workspace) HistoricalExport(ctx context.Context, device artifact.Digest, identity agefile.Identity, v artifact.Version, dst io.Writer) error {
	header, epoch, err := w.historicalCommit(ctx, w.repo.Store, device, identity, v.Commit)
	if err != nil {
		return err
	}
	changes, err := epoch.readChanges(ctx, w.repo.Store, header, verification{})
	if err != nil {
		return err
	}
	for _, e := range changes.Edits {
		if e.Artifact != v.Artifact || e.Value == nil {
			continue
		}
		return epoch.writeMaterial(ctx, w.repo.Store, e.Value.Material, dst)
	}
	return storage.ErrNotFound
}

func (w *Workspace) historicalCommit(ctx context.Context, s storage.Store, device artifact.Digest, identity agefile.Identity, id artifact.Digest) (*Commit, *Epoch, error) {
	_, header, err := w.verifiedHeader(ctx, s, id)
	if err != nil {
		return nil, nil, err
	}
	epoch, err := w.historicalEpoch(ctx, device, header.Keys, identity)
	return header, epoch, err
}

func (w *Workspace) historicalEpoch(ctx context.Context, device, keyID artifact.Digest, identity agefile.Identity) (*Epoch, error) {
	return w.openHistoricalEpoch(ctx, w.repo.Store, device, keyID, identity)
}

func (w *Workspace) openHistoricalEpoch(ctx context.Context, store storage.Store, device, keyID artifact.Digest, identity agefile.Identity) (*Epoch, error) {
	if !w.controls.canRead(w.epoch.Scope, device) {
		return nil, artifact.ErrAuthority
	}
	plan, manager, err := w.controls.epochPlan(w.epoch.Scope, keyID)
	if err != nil {
		return nil, err
	}
	wire, err := fetchManagement(ctx, store, storage.ArtifactKeys, keyID)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(plan.Readers, func(r Reader) bool { return r.Device == device }) {
		return plan.Open(wire, keyID, manager, device, identity)
	}
	epoch, err := plan.Describe(wire, keyID, manager)
	if err != nil {
		return nil, err
	}
	return w.openHistoryGrant(ctx, store, epoch, device, identity)
}

func (w *Workspace) openHistoryGrant(ctx context.Context, store storage.Store, epoch *Epoch, device artifact.Digest, identity agefile.Identity) (*Epoch, error) {
	for _, g := range w.controls.Head.control.Grants {
		frame, err := store.FetchHead(ctx, storage.ArtifactGrant, "", address(g))
		if err != nil {
			return nil, err
		}
		var envelope signed
		var grant historyGrant
		if artifact.DecodeFrame(frame, &envelope) != nil || artifact.DecodeFrame(envelope.Body, &grant) != nil {
			return nil, artifact.ErrInvalid
		}
		if grant.Keys != epoch.Keys || grant.Wrap.Device != device {
			continue
		}
		parent := w.controls.records[grant.Control]
		if parent == nil || !w.controls.approvedGrant(g, &grant) || !parent.decision.Allowed(deviceName(grant.Author), policy.PolicyChange, policy.Target{}) {
			return nil, artifact.ErrAuthority
		}
		manager := parent.control.principal(grant.Author)
		if manager == nil {
			return nil, artifact.ErrAuthority
		}
		return epoch.OpenHistory(frame, g, parent.id, device, manager.signingKey(), identity)
	}
	return nil, artifact.ErrAuthority
}
