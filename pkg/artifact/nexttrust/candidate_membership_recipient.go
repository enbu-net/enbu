package nexttrust

import (
	"context"
	"slices"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

type CandidateMembershipRecipientInput struct {
	Initial  CandidateFixtureInput // public context; Authority identity is not used
	Receipt  *CandidatePinReceipt
	Device   nextwire.DeviceID
	Identity *agefile.HybridIdentity
	Version  nextwire.VersionID
}
type CandidateMembershipRecipientObservation struct {
	Device     nextwire.DeviceID
	Generation uint64
	CanWrite   bool
	Material   *CandidateFixtureMaterialObservation
}

// CheckCandidateMembershipRecipient opens the actual member's selected
// current key/role and optionally exact full material, at a previously
// independently verified local membership receipt. It does not receive
// the Authority's private identity or claim latest-head discovery.
func CheckCandidateMembershipRecipient(ctx context.Context, source *CandidateFixtureOCIReader, in *CandidateMembershipRecipientInput, b CandidateFixtureBudget) (*CandidateMembershipRecipientObservation, error) {
	if source == nil || in == nil || in.Identity == nil || !in.Receipt.valid() || in.Receipt.membership == nil || in.Initial.Identity != nil {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*CandidateMembershipRecipientObservation, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		t, err := checkCandidatePublicInitialTrust(ctx, reader, &in.Initial, b)
		if err != nil {
			return nil, err
		}
		if err = candidateGenesisSingleOwner(ctx, reader, t, &in.Initial.Root, b); err != nil {
			return nil, err
		}
		return candidateReadMembershipRecipient(ctx, reader, t, in, b)
	})
}
func candidateOpenVerifiedMembershipRecipientScope(ctx context.Context, reader candidateObjectReader, t *candidateInitialTrust, in *CandidateMembershipRecipientInput, b CandidateFixtureBudget) (*candidateAuthenticatedScope, error) {
	r := in.Receipt
	p := r.membership
	genesis := t.anchor
	v := CandidatePinValue{Workspace: genesis.body.Workspace, Scope: genesis.body.Scope, Device: t.device, Root: t.grant.root.ref, Grant: t.grant.ref, Anchor: genesis.ref, Term: t.grant.body.Term}
	if !sameCandidatePinIdentity(&r.value, &v) || p.anchors[0] != genesis.ref {
		return nil, ErrCandidatePinIdentity
	}
	wire, err := candidateRecord(ctx, reader, &r.cut.Anchor, CandidateFixtureAnchorControl, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	a, err := CheckAnchor(t.grant, r.value.Anchor, wire, t.cardWire, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	if a.ref != r.value.Anchor || a.body.Seq != r.value.Sequence || a.body.Keys.Generation != p.generation || a.body.Previous == nil || *a.body.Previous != r.prior.Anchor || a.body.Deletions != nil || !slices.Equal(a.body.Keys.Skips, candidateExpectedSkips(p.anchors, a.body.Seq)) {
		return nil, ErrLink
	}
	now := candidateTransitionTrust(t, a, &r.cut.Anchor, in.Device)
	// An authenticated seat absence is distinct from a missing card/root.
	if _, err = candidateSeat(ctx, reader, now, in.Device, b); err != nil {
		return nil, err
	}
	scope, err := candidateOpenTransitionScope(ctx, reader, now, in.Identity, b)
	if err != nil {
		return nil, err
	}
	if scope.roles[in.Device] == nil {
		scope.close()
		return nil, artifact.ErrAuthority
	}
	return scope, nil
}

func candidateReadMembershipRecipient(ctx context.Context, reader candidateObjectReader, t *candidateInitialTrust, in *CandidateMembershipRecipientInput, b CandidateFixtureBudget) (*CandidateMembershipRecipientObservation, error) {
	scope, err := candidateOpenVerifiedMembershipRecipientScope(ctx, reader, t, in, b)
	if err != nil {
		return nil, err
	}
	defer scope.close()
	r := in.Receipt
	p := r.membership
	a := scope.trust.anchor
	role := scope.roles[in.Device]
	out := &CandidateMembershipRecipientObservation{Device: in.Device, Generation: p.generation, CanWrite: slices.Contains(role.person.Rights, nextwire.WriteRight)}
	if in.Version == (nextwire.VersionID{}) {
		return out, nil
	}
	if b.Material.MaxRequests < 1 {
		return nil, nextwire.ErrPayloadBudget
	}
	snap, err := candidateSnapshot(ctx, reader, scope, a, &r.cut.Snapshot, b)
	if err != nil {
		return nil, err
	}
	selected := candidateFindVersion(snap.candidates, in.Version)
	if selected == nil || selected.Value == nil {
		return nil, ErrCandidateMaterialUnavailable
	}
	c := candidateMaterialContext{reader: reader, budget: b.Material}
	req := &CandidateFixtureMaterialRequest{Version: in.Version, Source: CandidateMaterialSuccessorRoot, Mode: CandidateMaterialFull}
	material, err := c.readSelected(ctx, req, &candidateMaterialSource{value: selected.Value, anchor: a, locator: &r.cut.Snapshot})
	if err != nil {
		return nil, err
	}
	out.Material = material
	return out, nil
}
