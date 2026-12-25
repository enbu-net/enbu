package nexttrust

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"reflect"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

type CandidateFixtureMembershipMode uint8

const (
	CandidateFixtureAddReader CandidateFixtureMembershipMode = iota + 1
	CandidateFixtureGrantWriter
)

type CandidateFixtureAdmissionInput struct {
	Initial             CandidateFixtureInput
	Commits             []CandidateFixtureLocator
	Cut                 CandidateFixtureCut
	Mode                CandidateFixtureMembershipMode
	Participant         nextwire.DeviceID
	ParticipantIdentity *agefile.HybridIdentity
	MaterialReads       []CandidateFixtureMaterialRequest
}
type CandidateFixtureAdmissionObservation struct {
	Mode                                                               CandidateFixtureMembershipMode
	OldGeneration, NewGeneration                                       uint64
	CheckedSuccessor                                                   nextwire.RecordRef
	NewSnapshotDigest                                                  nextwire.SnapshotDigest
	ChangedRosterPages                                                 int
	CheckedPageKeyWraps                                                int
	OldBootstrapPages, NewContinuingRolePages, NewParticipantRolePages int
	ContinuingHPKEOpens, ParticipantHPKEOpens                          int
	KeySeparated                                                       bool
	RootSecretChanged                                                  bool
	PreservedBlobDescriptors                                           int
	SelectedParticipantMaterial                                        []CandidateFixtureMaterialObservation
}

var ErrCandidateMembershipTransition = errors.New("candidate fixture unsupported or mismatched membership transition")

// RunCandidateFixtureAdmission proves a narrow actual same-term one-page
// membership transition with independently opened continuing/participant
// key paths and full data projection. It does not authorize production
// membership, pin/revocation advancement, or random-key freshness.
func RunCandidateFixtureAdmission(ctx context.Context, source candidateFixtureSource, in *CandidateFixtureAdmissionInput, b CandidateFixtureBudget) (*CandidateFixtureAdmissionObservation, error) {
	return secretmem.Run(func() (*CandidateFixtureAdmissionObservation, error) {
		return runCandidateFixtureAdmission(ctx, source, in, b)
	})
}
func runCandidateFixtureAdmission(ctx context.Context, source candidateFixtureSource, in *CandidateFixtureAdmissionInput, b CandidateFixtureBudget) (*CandidateFixtureAdmissionObservation, error) {
	if source == nil || in == nil || in.ParticipantIdentity == nil || in.Initial.Identity == nil || in.Participant == in.Initial.Device || in.Initial.Cut != nil || len(in.Initial.Commits) != 0 || len(in.Initial.MaterialReads) != 0 || in.Initial.PathMode > CandidateFixtureSparseIndexedPath {
		return nil, artifact.ErrInvalid
	}
	if in.Mode != CandidateFixtureAddReader && in.Mode != CandidateFixtureGrantWriter {
		return nil, artifact.ErrInvalid
	}
	if len(in.Commits) > b.Replay.MaxCommits {
		return nil, nextwire.ErrPayloadBudget
	}
	reader, err := source.candidateOperation()
	if err != nil {
		return nil, err
	}
	trust, err := checkCandidateInitialTrust(ctx, reader, &in.Initial, b)
	if err != nil {
		return nil, err
	}
	old, err := candidateOpenScope(ctx, reader, trust, in.Initial.Identity, b)
	if err != nil {
		return nil, err
	}
	defer old.close()
	base, err := candidateSnapshot(ctx, reader, old, trust.anchor, &in.Initial.Snapshot, b)
	if err != nil {
		return nil, err
	}
	records, err := candidateCommitRecords(ctx, reader, old, in.Commits, b)
	if err != nil {
		return nil, err
	}
	core, err := replayEpochCore(trust.anchor, base.candidates, records, b.Replay)
	if err != nil {
		return nil, err
	}
	return candidateAdmissionSuccessor(ctx, reader, old, base, core, in, b)
}

type candidateAdmissionChecked struct {
	observation *CandidateFixtureAdmissionObservation
	scope       *candidateAuthenticatedScope
	snapshot    *candidateAuthenticatedSnapshot
}

func candidateAdmissionSuccessor(ctx context.Context, reader candidateObjectReader, old *candidateAuthenticatedScope, base *candidateAuthenticatedSnapshot, core *replayCoreResult, in *CandidateFixtureAdmissionInput, b CandidateFixtureBudget) (*CandidateFixtureAdmissionObservation, error) {
	checked, err := candidateAdmissionStep(ctx, reader, old, base, core, in, nil, b)
	if err != nil {
		return nil, err
	}
	defer checked.scope.close()
	return checked.observation, nil
}
func candidateAdmissionStep(ctx context.Context, reader candidateObjectReader, old *candidateAuthenticatedScope, base *candidateAuthenticatedSnapshot, core *replayCoreResult, in *CandidateFixtureAdmissionInput, previous []*AnchorProof, b CandidateFixtureBudget) (*candidateAdmissionChecked, error) {
	cut, err := candidateReadExactSuccessor(ctx, reader, old, &in.Cut.Anchor, b)
	if err != nil {
		return nil, err
	}
	if err := checkAdmissionSeriesSkips(previous, cut); err != nil {
		return nil, err
	}
	if cut.body.Horizon == nil || *cut.body.Horizon != old.trust.anchor.ref || !candidateMembershipKeys(old.trust.anchor, cut, in.Mode) {
		return nil, ErrCandidateMembershipTransition
	}
	if in.Mode == CandidateFixtureGrantWriter {
		if _, err := old.roleFor(ctx, reader, in.Participant, nil, b); err != nil {
			return nil, err
		}
	}
	continuingTrust := candidateTransitionTrust(old.trust, cut, &in.Cut.Anchor, old.trust.device)
	continuing, err := candidateOpenTransitionScope(ctx, reader, continuingTrust, in.Initial.Identity, b)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			continuing.close()
		}
	}()
	participantTrust := candidateTransitionTrust(old.trust, cut, &in.Cut.Anchor, in.Participant)
	participant, err := candidateOpenTransitionScope(ctx, reader, participantTrust, in.ParticipantIdentity, b)
	if err != nil {
		return nil, err
	}
	defer participant.close()
	checked, err := candidateFinishAdmission(ctx, reader, old, continuing, participant, base, core, cut, in, b)
	if err != nil {
		return nil, err
	}
	if in.Mode == CandidateFixtureAddReader {
		if err := old.membership.add(in.Participant, *participant.roles[in.Participant].person.Leaf); err != nil {
			return nil, err
		}
	}
	continuing.membership = old.membership
	continuing.trust.verifiedCards[in.Participant] = participant.roles[in.Participant].card
	keep = true
	return checked, nil
}

func candidateFinishAdmission(ctx context.Context, reader candidateObjectReader, old, continuing, participant *candidateAuthenticatedScope, base *candidateAuthenticatedSnapshot, core *replayCoreResult, cut *AnchorProof, in *CandidateFixtureAdmissionInput, b CandidateFixtureBudget) (*candidateAdmissionChecked, error) {
	if !bytes.Equal(continuing.key, participant.key) || continuing.rootFingerprint != participant.rootFingerprint || !sameContinuingPerson(old, continuing) {
		return nil, ErrCandidateMembershipTransition
	}
	if err := candidateVerifyAdmissionPages(ctx, reader, old, continuing, participant, in, b); err != nil {
		return nil, err
	}
	separated := !bytes.Equal(old.key, continuing.key)
	rootChanged := old.rootFingerprint != continuing.rootFingerprint
	if separated != (in.Mode == CandidateFixtureAddReader) || rootChanged != separated {
		return nil, ErrCandidateMembershipTransition
	}

	checked, err := candidateVerifyProjection(ctx, reader, continuing, core, cut, &in.Cut, b)
	if err != nil {
		return nil, err
	}
	if _, err = candidateVerifyProjection(ctx, reader, participant, core, cut, &in.Cut, b); err != nil {
		return nil, err
	}
	if separated {
		if err := candidateVerifyKeySeparation(ctx, reader, old, continuing, base, checked.snapshot, in.Participant, b); err != nil {
			return nil, err
		}
	}
	preserved := 0
	for i := range core.live {
		if v := core.live[i].Value; v != nil && v.Material.Blob != nil {
			preserved++
		}
	}
	out := &CandidateFixtureAdmissionObservation{Mode: in.Mode, OldGeneration: old.trust.anchor.body.Keys.Generation, NewGeneration: cut.body.Keys.Generation, CheckedSuccessor: checked.anchor.ref, NewSnapshotDigest: checked.anchor.body.SnapshotDigest, ChangedRosterPages: 1, CheckedPageKeyWraps: len(continuing.roster), PreservedBlobDescriptors: preserved, OldBootstrapPages: old.bootstrapPages, NewContinuingRolePages: continuing.rolePages, NewParticipantRolePages: participant.rolePages, ContinuingHPKEOpens: continuing.readerHPKEOpens, ParticipantHPKEOpens: participant.readerHPKEOpens, KeySeparated: separated, RootSecretChanged: rootChanged}
	if len(in.MaterialReads) > 0 {
		for i := range in.MaterialReads {
			if in.MaterialReads[i].Source != CandidateMaterialSuccessorRoot {
				return nil, ErrHandoverUnsupported
			}
		}
		selected := candidateMaterialContext{reader: reader, input: &CandidateFixtureInput{Cut: &in.Cut, MaterialReads: in.MaterialReads}, core: core, cut: checked.anchor, budget: b.Material}
		out.SelectedParticipantMaterial, err = selected.read(ctx)
		if err != nil {
			return nil, err
		}
	}
	return &candidateAdmissionChecked{observation: out, scope: continuing, snapshot: checked.snapshot}, nil
}

func candidateTransitionTrust(old *candidateInitialTrust, cut *AnchorProof, loc *CandidateFixtureLocator, device nextwire.DeviceID) *candidateInitialTrust {
	return &candidateInitialTrust{grant: old.grant, anchor: cut, device: device, card: old.card, cardWire: old.cardWire, anchorRoot: *loc, pathMode: old.pathMode, verifiedCards: maps.Clone(old.verifiedCards)}
}
func candidateMembershipKeys(old, cut *AnchorProof, mode CandidateFixtureMembershipMode) bool {
	a, b := &old.body.Keys, &cut.body.Keys
	if a.Root != b.Root || a.Roster == b.Roster || len(a.Recovery) != 0 || len(b.Recovery) != 0 {
		return false
	}
	if mode == CandidateFixtureAddReader {
		return a.Generation != ^uint64(0) && b.Generation == a.Generation+1 && a.Seats != b.Seats && a.Tree != b.Tree
	}
	return a.Generation == b.Generation && a.Tree == b.Tree && a.Seats == b.Seats && a.Paths == b.Paths
}
func sameContinuingPerson(old, newScope *candidateAuthenticatedScope) bool {
	id := old.trust.device
	return old.roles[id] != nil && newScope.roles[id] != nil && reflect.DeepEqual(&old.roles[id].person, &newScope.roles[id].person)
}

// Actual key separation against the already verified old and new
// Snapshot ciphertexts, plus selected old-tree absence observation.
// No claim of what a real device may have saved or obtained elsewhere.
func candidateVerifyKeySeparation(ctx context.Context, reader candidateObjectReader, old, newScope *candidateAuthenticatedScope, oldSnap, newSnap *candidateAuthenticatedSnapshot, participant nextwire.DeviceID, b CandidateFixtureBudget) error {
	if _, err := candidateFindLeaf(ctx, reader, old.trust, old.root, participant, b); !errors.Is(err, artifact.ErrAuthority) {
		if err != nil {
			return err
		}
		return ErrCandidateMembershipTransition
	}
	if oldSnap == nil || newSnap == nil || oldSnap.scope != old || newSnap.scope != newScope || oldSnap.pack == nil || newSnap.pack == nil {
		return artifact.ErrInvalid
	}
	// Both ciphertexts were already independently authenticated in this
	// operation under their respective keys. Reuse those exact checked
	// encrypted bytes rather than fetch the same Snapshot roots again.
	if err := candidateRejectOtherKey(oldSnap.pack, newScope, b); err != nil {
		return err
	}
	return candidateRejectOtherKey(newSnap.pack, old, b)
}
func candidateRejectOtherKey(pack *nextwire.Pack, other *candidateAuthenticatedScope, b CandidateFixtureBudget) error {
	plain, err := candidateOpenPack(pack, other.key, b.Payload.MaxBytes)
	if err == nil {
		clear(plain)
		return ErrCandidateMembershipTransition
	}
	return nil
}
