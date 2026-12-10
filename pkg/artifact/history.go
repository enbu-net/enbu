package artifact

import (
	"context"
	"io"
	"slices"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
)

func (w *Workspace) GrantEarlierEpoch(ctx context.Context, manager signing.Signer, identity agefile.Identity, device, keyID Digest) (Digest, error) {
	head := w.controls.Head
	member := head.control.principal(device)
	if member == nil || keyID == w.epoch.Keys || !w.controls.canRead(w.epoch.Scope, device) {
		return Digest{}, ErrAuthority
	}
	author, err := authorID(manager.Public())
	if err != nil {
		return Digest{}, err
	}
	if !head.decision.Allowed(deviceName(author), policy.PolicyChange, policy.Target{}) {
		return Digest{}, ErrAuthority
	}
	epoch, err := w.historicalEpoch(ctx, author, keyID, identity)
	if err != nil {
		return Digest{}, err
	}
	raw, grantID, err := epoch.GrantHistory(head.id, Reader{Device: device, Recipient: member.Recipient}, manager)
	if err != nil {
		return Digest{}, err
	}
	next, err := w.nextControl()
	if err != nil {
		return Digest{}, err
	}
	next.Grants = slices.Clone(next.Grants)
	next.Grants = append(next.Grants, grantID)
	slices.SortFunc(next.Grants, compareDigest)
	if err := w.repo.Store.Publish(ctx, storage.Object{Kind: storage.ArtifactGrant, Rev: address(grantID), Head: raw}); err != nil {
		return Digest{}, err
	}
	return w.publishControl(ctx, manager, next)
}

func (c *Controls) canRead(scope ID, device Digest) bool {
	return c.Head.control.space(scope) != nil && c.Head.decision.Allowed(deviceName(device), policy.EnvRead, policy.Target{Env: scopeName(scope)})
}

// HistoricalExport opens the named Commit's epoch through a device wrap or an
// explicit grant anchored in an accepted Control and stages its exact bytes.
func (w *Workspace) HistoricalExport(ctx context.Context, device Digest, identity agefile.Identity, v Version, dst io.Writer) error {
	header, err := w.commitHeader(ctx, v.Commit)
	if err != nil {
		return err
	}
	epoch, err := w.historicalEpoch(ctx, device, header.Keys, identity)
	if err != nil {
		return err
	}
	view := *w
	view.epoch = epoch
	changes, err := view.readCommit(ctx, v.Commit)
	if err != nil {
		return err
	}
	for _, e := range changes.Edits {
		if e.Artifact != v.Artifact || e.Value == nil {
			continue
		}
		return view.readMaterial(ctx, e.Value.Material, dst)
	}
	return storage.ErrNotFound
}

func (w *Workspace) historicalEpoch(ctx context.Context, device, keyID Digest, identity agefile.Identity) (*Epoch, error) {
	if !w.controls.canRead(w.epoch.Scope, device) {
		return nil, ErrAuthority
	}
	origin, err := w.controls.findEpoch(w.epoch.Scope, keyID)
	if err != nil {
		return nil, err
	}
	plan, manager, err := w.controls.keyPlan(origin, w.epoch.Scope)
	if err != nil {
		return nil, err
	}
	wire, err := w.repo.Store.FetchHead(ctx, storage.ArtifactKeys, "", address(keyID))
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
	return w.openHistoryGrant(ctx, epoch, device, identity)
}

func (c *Controls) findEpoch(scope ID, key Digest) (*VerifiedControl, error) {
	var origin *VerifiedControl
	for _, r := range c.records {
		if s := r.control.space(scope); s == nil || s.Keys != key {
			continue
		}
		reused := slices.ContainsFunc(r.control.Parents, func(id Digest) bool {
			s := c.records[id].control.space(scope)
			return s != nil && s.Keys == key
		})
		if !reused {
			if origin != nil {
				return nil, ErrAuthority
			}
			origin = r
		}
	}
	if origin == nil {
		return nil, ErrAuthority
	}
	return origin, nil
}

func (w *Workspace) openHistoryGrant(ctx context.Context, epoch *Epoch, device Digest, identity agefile.Identity) (*Epoch, error) {
	for _, g := range w.controls.Head.control.Grants {
		frame, err := w.repo.Store.FetchHead(ctx, storage.ArtifactGrant, "", address(g))
		if err != nil {
			return nil, err
		}
		var envelope signed
		var grant historyGrant
		if decodeFrame(frame, &envelope) != nil || decodeFrame(envelope.Body, &grant) != nil {
			return nil, ErrInvalid
		}
		if grant.Keys != epoch.Keys || grant.Wrap.Device != device {
			continue
		}
		parent := w.controls.records[grant.Control]
		if parent == nil || !w.controls.approvedGrant(g, &grant) || !parent.decision.Allowed(deviceName(grant.Author), policy.PolicyChange, policy.Target{}) {
			return nil, ErrAuthority
		}
		manager := parent.control.principal(grant.Author)
		if manager == nil {
			return nil, ErrAuthority
		}
		return epoch.OpenHistory(frame, g, parent.id, device, manager.signingKey(), identity)
	}
	return nil, ErrAuthority
}

func (c *Controls) approvedGrant(id Digest, g *historyGrant) bool {
	for _, v := range c.records {
		if v.control.Author == g.Author && slices.Equal(v.control.Parents, []Digest{g.Control}) && slices.Contains(v.control.Grants, id) {
			return true
		}
	}
	return false
}
