package nexttrust

import (
	"context"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// candidateScaleAuthorityReceipt is a private in-process verified
// authority proof, not a deserializable pin or permission oracle.
// It retains signed public chain evidence, exact locator/value IDs,
// opaque verified device/leaf inventory, history page metadata and
// high-entropy one-way rekey commitments only. No raw scope or material
// keys, plaintext snapshots, names, or member private identities survive.
type candidateScaleAuthorityReceipt struct {
	pathMode  CandidateFixturePathMode
	value     CandidatePinValue
	cut       CandidateFixtureCut
	anchors   []nextwire.RecordRef
	owners    []CandidateFixtureLocator
	verified  map[nextwire.RecordRef]*AnchorProof
	inventory *candidateRosterMembership
	history   []candidateMembershipHistoryPage
	rekey     *candidateMembershipRekeyState
	retired   map[nextwire.DeviceID]bool
}

func candidateCloneRosterMembership(m *candidateRosterMembership) *candidateRosterMembership {
	if m == nil {
		return nil
	}
	return &candidateRosterMembership{initial: m.initial, addedDevices: maps.Clone(m.addedDevices), addedLeaves: maps.Clone(m.addedLeaves)}
}
func candidateMakeScaleAuthorityReceipt(old *candidateMembershipContext, verified map[nextwire.RecordRef]*AnchorProof, loc *CandidateFixtureCut) (*candidateScaleAuthorityReceipt, error) {
	if old == nil || old.scope == nil || old.snapshot == nil || old.snapshot.scope != old.scope || loc == nil {
		return nil, artifact.ErrInvalid
	}
	s := old.scope
	a := s.trust.anchor
	g := s.trust.grant
	if s.trust.device != g.body.Authority || old.snapshotRoot != loc.Snapshot || s.trust.anchorRoot != loc.Anchor {
		return nil, artifact.ErrAuthority
	}
	r := &candidateScaleAuthorityReceipt{pathMode: s.trust.pathMode, value: CandidatePinValue{Workspace: a.body.Workspace, Scope: a.body.Scope, Device: s.trust.device, Root: g.root.ref, Grant: g.ref, Anchor: a.ref, Term: g.body.Term, Sequence: a.body.Seq}, cut: *loc, anchors: slices.Clone(old.anchors), owners: slices.Clone(old.scaleOwners), verified: maps.Clone(verified), inventory: candidateCloneRosterMembership(s.membership), history: slices.Clone(old.history), rekey: old.rekey.clone(), retired: maps.Clone(old.retiredScaleDevices)}
	if !r.valid() {
		return nil, artifact.ErrInvalid
	}
	return r, nil
}
func (r *candidateScaleAuthorityReceipt) valid() bool {
	if r == nil || (r.pathMode != CandidateFixtureDirectPath && r.pathMode != CandidateFixturePositionalIndexedPath) || !r.value.valid() || len(r.anchors) == 0 || len(r.anchors) > CandidateBoundedHistoryLimit+1 || uint64(len(r.anchors)) != r.value.Sequence+1 || len(r.verified) != len(r.anchors) || len(r.owners) != len(r.anchors) || r.anchors[len(r.anchors)-1] != r.value.Anchor || len(r.retired) > CandidateBoundedHistoryLimit || !r.rekey.valid() {
		return false
	}
	for i, ref := range r.anchors {
		if !candidateScaleReceiptLocator(&r.owners[i], ref, CandidateFixtureAnchorControl) {
			return false
		}
		a := r.verified[ref]
		if !a.valid() || a.ref != ref || a.body.Seq != uint64(i) || a.grant.ref != r.value.Grant || a.grant.root.ref != r.value.Root || a.grant.body.Term != r.value.Term || a.grant.body.Authority != r.value.Device || a.body.Workspace != r.value.Workspace || a.body.Scope != r.value.Scope {
			return false
		}
		if i == 0 {
			if a.body.Previous != nil {
				return false
			}
		} else if a.body.Previous == nil || *a.body.Previous != r.anchors[i-1] {
			return false
		}
	}
	if r.cut.Anchor != r.owners[len(r.owners)-1] || !candidateScaleReceiptLocator(&r.cut.Anchor, r.value.Anchor, CandidateFixtureAnchorControl) || !candidateScaleReceiptLocator(&r.cut.Snapshot, r.value.Anchor, CandidateFixtureSnapshotRoot) || !candidateScaleReceiptLocator(&r.cut.Coverage, r.value.Anchor, CandidateFixtureCoverageRoot) {
		return false
	}
	generation := r.verified[r.value.Anchor].body.Keys.Generation
	remaining := candidateBoundedHistoryMaxBytes
	if len(r.history) > CandidateBoundedHistoryLimit {
		return false
	}
	for _, h := range r.history {
		if h.id == (nextwire.ObjectID{}) || h.size <= 0 || h.size > remaining || h.generation < 1 || h.generation > generation {
			return false
		}
		remaining -= h.size
	}
	return true
}
func candidateReopenScaleAuthorityReceipt(ctx context.Context, reader candidateObjectReader, initial *CandidateFixtureInput, r *candidateScaleAuthorityReceipt, b CandidateFixtureBudget) (*candidateMembershipContext, error) {
	if !r.valid() || initial == nil || initial.Identity == nil {
		return nil, artifact.ErrInvalid
	}
	if initial.PathMode != r.pathMode {
		return nil, ErrCandidatePinIdentity
	}
	t, err := checkCandidateInitialTrust(ctx, reader, initial, b)
	if err != nil {
		return nil, err
	}
	if t.anchor.ref != r.anchors[0] || t.grant.ref != r.value.Grant || t.grant.root.ref != r.value.Root || t.device != r.value.Device {
		return nil, ErrCandidatePinIdentity
	}
	raw, err := candidateRecord(ctx, reader, &r.cut.Anchor, CandidateFixtureAnchorControl, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	a, err := CheckAnchor(t.grant, r.value.Anchor, raw, t.cardWire, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	if a.ref != r.value.Anchor || a.body.Seq != r.value.Sequence {
		return nil, ErrCandidatePinIdentity
	}
	return candidateReopenScaleAuthorityCurrent(ctx, reader, t, a, initial, r, b)
}
func candidateReopenScaleAuthorityCurrent(ctx context.Context, reader candidateObjectReader, t *candidateInitialTrust, a *AnchorProof, initial *CandidateFixtureInput, r *candidateScaleAuthorityReceipt, b CandidateFixtureBudget) (*candidateMembershipContext, error) {
	trust := candidateTransitionTrust(t, a, &r.cut.Anchor, t.device)
	s, err := candidateOpenTransitionScope(ctx, reader, trust, initial.Identity, b)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			s.close()
		}
	}()
	snap, err := candidateSnapshot(ctx, reader, s, a, &r.cut.Snapshot, b)
	if err != nil {
		return nil, err
	}
	if err = r.rekey.checkSnapshot(snap); err != nil {
		return nil, err
	}
	if err = candidateCheckMembershipHistoryIndex(ctx, reader, s, &r.cut.Snapshot, r.history, b); err != nil {
		return nil, err
	}
	s.membership = candidateCloneRosterMembership(r.inventory)
	if s.membership != nil {
		role := s.roles[s.trust.device]
		if role == nil || role.person.Leaf == nil || !s.membership.hasDevice(s.trust.device) || !s.membership.hasLeaf(*role.person.Leaf) {
			return nil, ErrCandidateMembershipTransition
		}
		for id := range r.retired {
			if s.membership.hasDevice(id) {
				return nil, ErrCandidateMembershipTransition
			}
		}
	}
	keep = true
	return &candidateMembershipContext{scope: s, snapshot: snap, snapshotRoot: r.cut.Snapshot, anchors: slices.Clone(r.anchors), scaleOwners: slices.Clone(r.owners), history: slices.Clone(r.history), rekey: r.rekey.clone(), retiredScaleDevices: maps.Clone(r.retired)}, nil
}

func candidateScaleReceiptLocator(loc *CandidateFixtureLocator, owner nextwire.RecordRef, role CandidateFixtureRole) bool {
	return candidateOwner(loc, owner, role) == nil && loc.Root == fixtureRootAddress(role, owner) && loc.Manifest != (CandidateFixtureManifestID{})
}
