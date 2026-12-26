package nexttrust

import (
	"context"
	"maps"
	"slices"

	agefile "filippo.io/age"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

// CandidatePinnedCheckpointWitness is an in-process read witness projected
// from an actual prior verified authority receipt, never decoded from a
// raw pin. Its caller must enforce that local accepted pin still matches.
// It carries only exact position, accepted own-role baseline and verified
// administrative owner bindings. No historical intent, old data roots,
// full membership state or publication receipt is retained/exposed.
type CandidatePinnedCheckpointWitness struct {
	pin              CandidatePinValue
	anchor, snapshot CandidateFixtureLocator
	ownBaselineKnown bool
	verified         map[nextwire.RecordRef]*AnchorProof
	owners           map[nextwire.RecordRef]CandidateFixtureLocator
}

func NewCandidatePinnedCheckpointWitness(prior *CandidateScaleAuthorityReceipt) (*CandidatePinnedCheckpointWitness, error) {
	if !prior.valid() {
		return nil, artifact.ErrInvalid
	}
	p := prior.proof
	if p.pathMode != CandidateFixtureDirectPath {
		return nil, ErrHandoverUnsupported
	}
	if p.inventory == nil || !p.inventory.hasDevice(p.value.Device) || p.retired[p.value.Device] {
		return nil, artifact.ErrAuthority
	}
	return &CandidatePinnedCheckpointWitness{pin: p.value, anchor: p.cut.Anchor, snapshot: p.cut.Snapshot, ownBaselineKnown: true, verified: maps.Clone(p.verified), owners: candidateScaleOwnerMap(p)}, nil
}

type CandidatePinnedCheckpointAccess struct {
	Genesis     nextwire.RecordRef
	Root, Grant CandidateFixtureLocator
	Device      nextwire.DeviceID
	Identity    *agefile.HybridIdentity
}

// CandidatePinnedCheckpointObservation verifies current state and optionally
// one chosen material's exact plaintext identity. It is not authorization
// for publication, a complete history/previous-cut audit, a rekey receipt,
// a new pin, or a claim about a newest provider head.
type CandidatePinnedCheckpointObservation struct {
	Pin                             CandidatePinValue
	KeyGeneration                   uint64
	CanRead, CanWrite               bool
	Live                            []nextwire.VersionID
	Tombstones, IndexedHistoryPages int
	Material                        *CandidateFixtureMaterialObservation
}

// ReadCandidatePinnedCheckpoint reopens only the exact accepted same-term
// current Root/Grant/Anchor, current selected seat/path/roster, Snapshot
// and encrypted history index. It does not read answered Join requests,
// previous Snapshots/Coverage or covered Commit roots.
func ReadCandidatePinnedCheckpoint(ctx context.Context, source *CandidateDeltaFixtureReader, access *CandidatePinnedCheckpointAccess, expected *CandidatePinValue, w *CandidatePinnedCheckpointWitness, selected *nextwire.VersionID, b CandidateFixtureBudget) (*CandidatePinnedCheckpointObservation, error) {
	if source == nil || access == nil || access.Identity == nil || expected == nil || w == nil || !w.ownBaselineKnown {
		return nil, artifact.ErrInvalid
	}
	if *expected != w.pin || access.Genesis != w.pin.Root || access.Root.Owner != w.pin.Root || access.Grant.Owner != w.pin.Grant || access.Device != w.pin.Device {
		return nil, ErrCandidatePinIdentity
	}
	if err := validatePinnedCheckpointRoutes(source, w); err != nil {
		return nil, err
	}
	return secretmem.Run(func() (*CandidatePinnedCheckpointObservation, error) {
		reader, err := source.candidateSeriesOperation(maps.Clone(w.verified))
		if err != nil {
			return nil, err
		}
		in := &CandidateFixtureInput{Genesis: access.Genesis, Root: access.Root, Grant: access.Grant, Anchor: w.anchor, Snapshot: w.snapshot, Device: access.Device, Identity: access.Identity}
		trust, err := checkCandidatePublicTrustAtSequence(ctx, reader, in, w.pin.Sequence, b)
		if err != nil {
			return nil, err
		}
		return candidateReadExactPinnedData(ctx, reader, trust, access.Identity, &w.pin, &w.snapshot, selected, b)
	})
}

func candidateReadExactPinnedData(ctx context.Context, reader candidateObjectReader, trust *candidateInitialTrust, identity *agefile.HybridIdentity, pin *CandidatePinValue, snapshotLoc *CandidateFixtureLocator, selected *nextwire.VersionID, b CandidateFixtureBudget) (*CandidatePinnedCheckpointObservation, error) {
	if trust.anchor.ref != pin.Anchor || trust.grant.ref != pin.Grant || trust.grant.body.Term != pin.Term || trust.grant.body.Authority != pin.Device || trust.anchor.body.Workspace != pin.Workspace || trust.anchor.body.Scope != pin.Scope {
		return nil, ErrCandidatePinIdentity
	}
	scope, err := candidateOpenTransitionScope(ctx, reader, trust, identity, b)
	if err != nil {
		return nil, err
	}
	defer scope.close()
	role := scope.roles[pin.Device]
	if role == nil || role.person.Leaf == nil || !slices.Contains(role.person.Rights, nextwire.ReadRight) {
		return nil, artifact.ErrAuthority
	}
	snapshot, err := candidateSnapshot(ctx, reader, scope, trust.anchor, snapshotLoc, b)
	if err != nil {
		return nil, err
	}
	pages, _, err := candidateMembershipHistoryIndex(ctx, reader, scope, snapshotLoc, b)
	if err != nil {
		return nil, err
	}
	out := &CandidatePinnedCheckpointObservation{Pin: *pin, KeyGeneration: trust.anchor.body.Keys.Generation, CanRead: true, CanWrite: slices.Contains(role.person.Rights, nextwire.WriteRight), Live: make([]nextwire.VersionID, 0, len(snapshot.candidates)), IndexedHistoryPages: len(pages)}
	return candidatePinnedCheckpointData(ctx, reader, snapshot, snapshotLoc, selected, out, b.Material)
}

func candidatePinnedCheckpointData(ctx context.Context, reader candidateObjectReader, snapshot *candidateAuthenticatedSnapshot, loc *CandidateFixtureLocator, selected *nextwire.VersionID, out *CandidatePinnedCheckpointObservation, b CandidateFixtureMaterialBudget) (*CandidatePinnedCheckpointObservation, error) {
	var value *nextwire.SnapshotCandidate
	for i := range snapshot.candidates {
		v := &snapshot.candidates[i]
		if v.Value == nil {
			out.Tombstones++
			continue
		}
		out.Live = append(out.Live, v.Version)
		if selected != nil && v.Version == *selected {
			value = v
		}
	}
	if selected == nil {
		return out, nil
	}
	if value == nil {
		return nil, ErrCandidateMaterialUnavailable
	}
	if b.MaxRequests < 1 {
		return nil, nextwire.ErrPayloadBudget
	}
	req := &CandidateFixtureMaterialRequest{Version: value.Version, Source: CandidateMaterialSuccessorRoot, Mode: CandidateMaterialFull}
	material := &candidateMaterialContext{reader: reader, budget: b}
	got, err := material.readSelected(ctx, req, &candidateMaterialSource{value: value.Value, anchor: snapshot.scope.trust.anchor, locator: loc})
	if err != nil {
		return nil, err
	}
	out.Material = got
	return out, nil
}
func validatePinnedCheckpointRoutes(source *CandidateDeltaFixtureReader, w *CandidatePinnedCheckpointWitness) error {
	if source.source == nil || !w.pin.valid() || w.anchor.Owner != w.pin.Anchor || w.snapshot.Owner != w.pin.Anchor || w.owners[w.pin.Anchor] != w.anchor {
		return ErrReference
	}
	if _, ok := source.byFull[w.anchor]; !ok {
		return ErrReference
	}
	for loc := range source.byFull {
		binding := source.byFull[loc]
		proof := w.verified[loc.Owner]
		if binding.Full != loc || binding.Owned != loc || w.owners[loc.Owner] != loc || !proof.valid() {
			return ErrReference
		}
		for id := range binding.Retained {
			owner := binding.Retained[id]
			old := w.verified[owner.Owner]
			if w.owners[owner.Owner] != owner || !old.valid() || !sameTerm(old, proof) || old.body.Seq >= proof.body.Seq {
				return ErrReference
			}
		}
	}
	return nil
}
