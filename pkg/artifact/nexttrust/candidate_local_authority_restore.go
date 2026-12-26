package nexttrust

import (
	"context"
	"slices"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

func validateCandidateAuthorityPrivate(p *candidateLocalAuthorityPrivate, pin *CandidatePinValue, generation uint64) (*candidateMembershipRekeyState, error) {
	if p == nil || p.Version != candidateLocalAuthorityVersion || !pin.valid() || p.Pin != *pin || generation == 0 || len(p.History) > CandidateBoundedHistoryLimit || len(p.Retired) > CandidateBoundedHistoryLimit || !strictAuthorityIDs(p.Retired) {
		return nil, artifact.ErrInvalid
	}
	if slices.Contains(p.Retired, pin.Device) {
		return nil, artifact.ErrAuthority
	}
	remaining := candidateBoundedHistoryMaxBytes
	seen := make(map[nextwire.ObjectID]bool, len(p.History))
	for _, h := range p.History {
		if h.ID == (nextwire.ObjectID{}) || seen[h.ID] || h.Size <= 0 || h.Size > remaining || h.Generation == 0 || h.Generation > generation {
			return nil, ErrCandidateHistoryMismatch
		}
		seen[h.ID] = true
		remaining -= h.Size
	}
	var state *candidateMembershipRekeyState
	if p.Rekey != nil {
		var err error
		state, err = decodeCandidateAuthorityRekey(p.Rekey)
		if err != nil {
			return nil, err
		}
	}
	switch p.InventoryState {
	case candidateAuthorityInventoryReady:
		if state.pending() {
			return nil, ErrCandidateMembershipTransition
		}
	case candidateAuthorityInventoryWithheld:
		if state == nil || len(p.Retired) == 0 {
			return nil, ErrCandidateMembershipTransition
		}
	default:
		return nil, artifact.ErrInvalid
	}
	return state, nil
}
func decodeCandidateAuthorityRekey(p *candidateLocalAuthorityRekey) (*candidateMembershipRekeyState, error) {
	if p == nil {
		return nil, artifact.ErrInvalid
	}
	if len(p.UsedKeys) > candidateLocalAuthorityItems || len(p.UsedChunks) > candidateLocalAuthorityItems || len(p.Pending) > candidateLocalAuthorityItems {
		return nil, nextwire.ErrPayloadBudget
	}
	if !strictAuthorityIDs(p.UsedKeys) || !strictAuthorityIDs(p.UsedChunks) {
		return nil, artifact.ErrInvalid
	}
	r := &candidateMembershipRekeyState{total: p.Total, remaining: make([]candidatePendingRekey, len(p.Pending)), usedKeys: make(map[[32]byte]bool, len(p.UsedKeys)), usedChunks: make(map[nextwire.ObjectID]bool, len(p.UsedChunks))}
	for _, id := range p.UsedKeys {
		r.usedKeys[id] = true
	}
	for _, id := range p.UsedChunks {
		r.usedChunks[id] = true
	}
	for i, v := range p.Pending {
		r.remaining[i] = candidatePendingRekey{version: v.Version, chunks: slices.Clone(v.Chunks)}
	}
	if !r.valid() {
		return nil, artifact.ErrInvalid
	}
	return r, nil
}

// RestoreCandidateEncryptedAuthorityCheckpoint is a distinct bounded
// local experiment, not remote discovery or authorization from a read
// observation. The caller's exact intact accepted local pin is the
// trust boundary. The signed encrypted admin observation was generated
// only from a previously verified actual authority receipt. Actual
// permanent signed administrative records, current identity/roster,
// Snapshot, Coverage and retained history are independently checked
// again before an opaque authority receipt is reconstructed. Whole
// valid local-state rollback is explicitly outside the spec guarantee.
func RestoreCandidateEncryptedAuthorityCheckpoint(ctx context.Context, source *CandidateDeltaFixtureReader, access *CandidatePinnedCheckpointAccess, expected *CandidatePinState, wire []byte, b CandidateFixtureBudget) (*CandidateScaleAuthorityReceipt, error) {
	if source == nil || source.source == nil || access == nil || access.Identity == nil || !expected.valid() {
		return nil, artifact.ErrInvalid
	}
	public, frame, err := decodeCandidateLocalAuthority(wire)
	if err != nil {
		return nil, err
	}
	pin := &public.Pin.Value
	if public.Pin != *expected || access.Genesis != pin.Root || access.Root.Owner != pin.Root || access.Grant.Owner != pin.Grant || access.Device != pin.Device {
		return nil, ErrCandidatePinIdentity
	}
	return secretmem.Run(func() (*CandidateScaleAuthorityReceipt, error) {
		base, err := source.source.candidateOperation()
		if err != nil {
			return nil, err
		}
		anchor, snapshot := public.Anchor.locator(), public.Snapshot.locator()
		in := &CandidateFixtureInput{Genesis: access.Genesis, Root: access.Root, Grant: access.Grant, Anchor: anchor, Snapshot: snapshot, Device: access.Device, Identity: access.Identity}
		trust, err := checkCandidatePublicTrustAtSequence(ctx, base, in, pin.Sequence, b)
		if err != nil {
			return nil, err
		}
		if err = verifyCandidateLocalAuthorityCard(ctx, base, trust, access, pin, frame, b); err != nil {
			return nil, err
		}
		state, ready, err := openCandidateLocalAuthorityState(public, access, trust)
		if err != nil {
			return nil, err
		}
		if err = readCandidateLocalAuthorityChain(ctx, base, trust, public, state, b.MaxRecordBytes); err != nil {
			return nil, err
		}
		if err = restoreCandidateLocalAuthorityData(ctx, source, trust, access, state, ready, b); err != nil {
			return nil, err
		}
		return &CandidateScaleAuthorityReceipt{proof: state}, nil
	})
}
func verifyCandidateLocalAuthorityCard(ctx context.Context, reader candidateObjectReader, trust *candidateInitialTrust, access *CandidatePinnedCheckpointAccess, pin *CandidatePinValue, frame *candidateLocalAuthorityFrame, b CandidateFixtureBudget) error {
	return verifyCandidateLocalAuthorityCardDomain(ctx, reader, trust, access, pin, frame, b, candidateLocalAuthorityDomain)
}
func verifyCandidateLocalAuthorityCardDomain(ctx context.Context, reader candidateObjectReader, trust *candidateInitialTrust, access *CandidatePinnedCheckpointAccess, pin *CandidatePinValue, frame *candidateLocalAuthorityFrame, b CandidateFixtureBudget, domain string) error {

	if trust.anchor.ref != pin.Anchor || trust.grant.ref != pin.Grant || trust.grant.body.Term != pin.Term || trust.grant.body.Authority != pin.Device || trust.anchor.body.Workspace != pin.Workspace || trust.anchor.body.Scope != pin.Scope {
		return ErrCandidatePinIdentity
	}
	if err := signing.Verify(trust.card.Key, domain, frame.Body, frame.Signature); err != nil {
		return err
	}
	return candidateCheckIdentity(ctx, reader, trust, access.Identity, b)
}
func openCandidateLocalAuthorityState(public *candidateLocalAuthorityPublic, access *CandidatePinnedCheckpointAccess, trust *candidateInitialTrust) (*candidateScaleAuthorityReceipt, bool, error) {
	plain, err := age.Decrypt(public.Ciphertext, access.Identity)
	if err != nil {
		return nil, false, err
	}
	defer clear(plain)
	var payload candidateLocalAuthorityPrivate
	if err = artifact.DecodeBounded(plain, &payload, CandidateLocalAuthorityMaxBytes); err != nil {
		return nil, false, err
	}
	return candidateLocalAuthorityStateFromPrivate(public, &payload, trust)
}
func candidateLocalAuthorityStateFromPrivate(public *candidateLocalAuthorityPublic, payload *candidateLocalAuthorityPrivate, trust *candidateInitialTrust) (*candidateScaleAuthorityReceipt, bool, error) {
	rekey, err := validateCandidateAuthorityPrivate(payload, &public.Pin.Value, trust.anchor.body.Keys.Generation)
	if err != nil {
		return nil, false, err
	}
	p := &candidateScaleAuthorityReceipt{pathMode: CandidateFixtureDirectPath, value: public.Pin.Value, cut: CandidateFixtureCut{Anchor: public.Anchor.locator(), Snapshot: public.Snapshot.locator(), Coverage: public.Coverage.locator()},
		anchors: make([]nextwire.RecordRef, 0, len(public.Owners)), owners: make([]CandidateFixtureLocator, 0, len(public.Owners)), verified: make(map[nextwire.RecordRef]*AnchorProof, len(public.Owners)), history: make([]candidateMembershipHistoryPage, len(payload.History)), retired: make(map[nextwire.DeviceID]bool, len(payload.Retired)), rekey: rekey}
	for i, h := range payload.History {
		p.history[i] = candidateMembershipHistoryPage{id: h.ID, size: h.Size, generation: h.Generation}
	}
	for _, id := range payload.Retired {
		p.retired[id] = true
	}
	return p, payload.InventoryState == candidateAuthorityInventoryReady, nil
}
func readCandidateLocalAuthorityChain(ctx context.Context, base candidateObjectReader, trust *candidateInitialTrust, public *candidateLocalAuthorityPublic, out *candidateScaleAuthorityReceipt, limit int) error {
	for i := range public.Owners {
		loc := public.Owners[i].Location.locator()
		a := trust.anchor
		if loc.Owner != a.ref {
			raw, err := candidateRecord(ctx, base, &loc, CandidateFixtureAnchorControl, limit)
			if err != nil {
				return err
			}
			a, err = CheckAnchor(trust.grant, loc.Owner, raw, trust.cardWire, limit)
			if err != nil {
				return err
			}
		}
		if a.body.Seq != uint64(i) || a.body.Keys.Root != trust.grant.root.ref || len(a.body.Keys.Recovery) != 0 ||
			!slices.Equal(a.body.Keys.Skips, candidateExpectedSkips(out.anchors, a.body.Seq)) {
			return ErrLink
		}
		if i == 0 {
			if a.body.Previous != nil {
				return ErrLink
			}
		} else if a.body.Previous == nil || *a.body.Previous != out.anchors[i-1] {
			return ErrLink
		}
		out.anchors = append(out.anchors, a.ref)
		out.owners = append(out.owners, loc)
		out.verified[a.ref] = a
	}
	if !out.valid() {
		return artifact.ErrInvalid
	}
	return nil
}
func restoreCandidateLocalAuthorityData(ctx context.Context, source *CandidateDeltaFixtureReader, trust *candidateInitialTrust, access *CandidatePinnedCheckpointAccess, p *candidateScaleAuthorityReceipt, ready bool, b CandidateFixtureBudget) error {
	// All exact owner coordinates and actual signed proofs are now
	// checked; do not accept a supplied route to an unverified root.
	if err := candidateValidateScaleRoutes(source, p, nil); err != nil {
		return err
	}
	reader, err := source.candidateSeriesOperation(p.verified)
	if err != nil {
		return err
	}
	scope, err := candidateOpenTransitionScope(ctx, reader, trust, access.Identity, b)
	if err != nil {
		return err
	}
	defer scope.close()
	if err = restoreCandidateLocalAuthorityMembership(ctx, reader, scope, p, ready, b); err != nil {
		return err
	}
	snapshot, err := candidateSnapshot(ctx, reader, scope, trust.anchor, &p.cut.Snapshot, b)
	if err != nil {
		return err
	}
	if err = p.rekey.checkSnapshot(snapshot); err != nil {
		return err
	}
	if _, err = candidateCutCoverage(ctx, reader, scope, trust.anchor, &p.cut.Coverage, b); err != nil {
		return err
	}
	if err = restoreCandidateLocalAuthorityHistory(ctx, reader, scope, p, b); err != nil {
		return err
	}
	if !p.valid() {
		return artifact.ErrInvalid
	}
	return nil
}
func restoreCandidateLocalAuthorityMembership(ctx context.Context, reader candidateObjectReader, scope *candidateAuthenticatedScope, p *candidateScaleAuthorityReceipt, ready bool, b CandidateFixtureBudget) error {
	inventory, err := scope.readCompleteRosterInventory(ctx, reader, b)
	if err != nil {
		return err
	}
	role := scope.roles[p.value.Device]
	if role == nil || role.person.Leaf == nil || !slices.Contains(role.person.Rights, nextwire.ReadRight) || !inventory.HasDevice(p.value.Device) || !inventory.HasLeaf(*role.person.Leaf) {
		return artifact.ErrAuthority
	}
	for id := range p.retired {
		if inventory.HasDevice(id) {
			return ErrCandidateMembershipTransition
		}
	}
	if ready {
		p.inventory = candidateRosterMembershipFromInventory(inventory)
	}
	// A verified complete read while rekey/refresh is withheld does not
	// promote the historical observation into an admission-ready inventory.
	return nil
}
func restoreCandidateLocalAuthorityHistory(ctx context.Context, reader candidateObjectReader, scope *candidateAuthenticatedScope, p *candidateScaleAuthorityReceipt, b CandidateFixtureBudget) error {
	if err := candidateCheckMembershipHistoryIndex(ctx, reader, scope, &p.cut.Snapshot, p.history, b); err != nil {
		return err
	}
	for _, h := range p.history {
		if h.size > b.MaxPackBytes {
			return nextwire.ErrPayloadBudget
		}
		raw, err := reader.Get(ctx, &p.cut.Snapshot, h.id, h.size)
		if err != nil {
			return err
		}
		if len(raw) != h.size {
			return ErrCandidateHistoryMismatch
		}
		if _, err = checkExactPack(scope.trust.anchor, h.id, nextwire.HistoryPage, raw, h.size); err != nil {
			return err
		}
	}
	return nil
}
