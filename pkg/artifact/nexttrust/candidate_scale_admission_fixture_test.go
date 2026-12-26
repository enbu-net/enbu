package nexttrust

import (
	"bytes"
	"context"
	"maps"
	"reflect"
	"slices"

	agefile "filippo.io/age"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

type CandidateScaleAdmissionForTestInput struct {
	Initial              CandidateFixtureInput
	Coverage             CandidateFixtureLocator
	Approval             CandidateReaderApproval
	Slot                 uint64
	Person               nextwire.PersonID
	Commits              []CandidateFixtureLocator
	ExistingDevice       *nextwire.DeviceID
	ExistingApproval     nextwire.ApprovalID
	AdditionalContinuing []CandidateTreeEditRecipientForTest
}

func (in *CandidateScaleAdmissionForTestInput) intent() *candidateScaleAdmissionIntent {
	out := &candidateScaleAdmissionIntent{approval: in.Approval, slot: in.Slot, person: in.Person, commits: in.Commits}
	if in.ExistingDevice != nil {
		out.existing = &candidateDeviceAdmissionSelection{device: *in.ExistingDevice, approval: in.ExistingApproval}
	}
	return out
}

type CandidateScaleAdmissionPlanForTest struct {
	Cut                                                                              CandidateFixtureCut
	Bundles                                                                          []CandidateFixtureBundle
	Participant                                                                      nextwire.DeviceID
	Approval                                                                         nextwire.ApprovalID
	Generation                                                                       uint64
	AuthorReads, InitialReads, TreeReads, TreeIntroduced, RosterChanged, SeatChanged int
}
type CandidateScaleAdmissionReadbackForTest struct {
	InitialReads, InitialManifests, VerifyReads, RecipientReads, VerifyManifests, RecipientManifests int
	ContinuingReads, ContinuingManifests                                                             int
	CheckedControlIDs                                                                                []nextwire.ObjectID
	Live, History                                                                                    int
}

func candidateOpenScaleGenesisForTest(ctx context.Context, r candidateObjectReader, in *CandidateScaleAdmissionForTestInput, b CandidateFixtureBudget) (*candidateMembershipContext, error) {
	t, err := checkCandidateInitialTrust(ctx, r, &in.Initial, b)
	if err != nil {
		return nil, err
	}
	s, err := candidateOpenScope(ctx, r, t, in.Initial.Identity, b)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			s.close()
		}
	}()
	snap, err := candidateSnapshot(ctx, r, s, t.anchor, &in.Initial.Snapshot, b)
	if err != nil {
		return nil, err
	}
	if len(snap.candidates) != 0 {
		return nil, ErrSnapshotAuditMismatch
	}
	if err = candidateGenesisHistory(ctx, r, s, &in.Initial.Snapshot, b); err != nil {
		return nil, err
	}
	cov, err := candidateCutCoverage(ctx, r, s, t.anchor, &in.Coverage, b)
	if err != nil {
		return nil, err
	}
	if len(cov.Covered) != 0 || len(cov.Handles) != 0 {
		return nil, ErrCandidateCoverageMismatch
	}
	keep = true
	return &candidateMembershipContext{scope: s, snapshot: snap, snapshotRoot: in.Initial.Snapshot, anchors: []nextwire.RecordRef{t.anchor.ref}, scaleOwners: []CandidateFixtureLocator{in.Initial.Anchor}}, nil
}
func CandidateAuthorScaleAdmissionForTest(ctx context.Context, source *CandidateFixtureReader, in *CandidateScaleAdmissionForTestInput, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateScaleAdmissionPlanForTest, error) {
	return secretmem.Run(func() (*CandidateScaleAdmissionPlanForTest, error) {
		r, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		initial := &candidateCountingReader{reader: r}
		old, err := candidateOpenScaleGenesisForTest(ctx, initial, in, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer old.scope.close()
		a := &candidateCountingReader{reader: r}
		p, err := candidateAuthorScaleAdmission(ctx, a, old, &in.Initial, in.intent(), signer, b)
		if err != nil {
			return nil, err
		}
		return &CandidateScaleAdmissionPlanForTest{Cut: p.Cut, Bundles: p.Bundles, Participant: p.Participant, Approval: p.Approval, Generation: p.Generation, AuthorReads: a.reads, InitialReads: initial.reads, TreeReads: p.TreeReads, TreeIntroduced: p.TreeIntroduced, RosterChanged: p.RosterChanged, SeatChanged: p.SeatChanged}, nil
	})
}

type candidateScaleAuditReader struct {
	reader  candidateObjectReader
	control CandidateFixtureLocator
	seen    map[nextwire.ObjectID]bool
}

func (r *candidateScaleAuditReader) Get(ctx context.Context, loc *CandidateFixtureLocator, id nextwire.ObjectID, maxBytes int) ([]byte, error) {
	raw, err := r.reader.Get(ctx, loc, id, maxBytes)
	if err == nil && *loc == r.control {
		r.seen[id] = true
	}
	return raw, err
}
func (r *candidateScaleAuditReader) candidateCanBatch() bool {
	b, ok := r.reader.(candidateBatchObjectReader)
	return ok && b.candidateCanBatch()
}
func (r *candidateScaleAuditReader) candidateBatch(ctx context.Context, loc *CandidateFixtureLocator, ids []nextwire.ObjectID, maxBytes int) ([][]byte, error) {
	b, ok := r.reader.(candidateBatchObjectReader)
	if !ok || !b.candidateCanBatch() {
		return nil, ErrHandoverUnsupported
	}
	raw, err := b.candidateBatch(ctx, loc, ids, maxBytes)
	if err == nil && *loc == r.control {
		for _, id := range ids {
			r.seen[id] = true
		}
	}
	return raw, err
}
func CandidateCheckScaleAdmissionForTest(ctx context.Context, base *CandidateFixtureOCIReader, delta *CandidateDeltaFixtureReader, in *CandidateScaleAdmissionForTestInput, loc *CandidateFixtureCut, recipient *agefile.HybridIdentity, continuing CandidateTreeEditRecipientForTest, b CandidateFixtureBudget) (*CandidateScaleAdmissionReadbackForTest, error) {
	return secretmem.Run(func() (*CandidateScaleAdmissionReadbackForTest, error) {
		ir, err := base.candidateOperation()
		if err != nil {
			return nil, err
		}
		ic := &candidateCountingReader{reader: ir}
		old, err := candidateOpenScaleGenesisForTest(ctx, ic, in, b)
		if err != nil {
			return nil, err
		}
		defer old.scope.close()
		verified := map[nextwire.RecordRef]*AnchorProof{old.scope.trust.anchor.ref: old.scope.trust.anchor}
		dr, err := delta.candidateSeriesOperation(verified)
		if err != nil {
			return nil, err
		}
		ac := &candidateScaleAuditReader{reader: dr, control: loc.Anchor, seen: make(map[nextwire.ObjectID]bool)}
		vc := &candidateCountingReader{reader: ac}
		next, err := candidateCheckScaleAdmission(ctx, vc, old, &in.Initial, in.intent(), loc, b)
		if err != nil {
			return nil, err
		}
		defer next.scope.close()
		checked := &CandidateScaleAdmissionReadbackForTest{InitialReads: ic.reads, InitialManifests: candidateSeriesManifestReads(ir), VerifyReads: vc.reads, VerifyManifests: candidateSeriesManifestReads(dr), CheckedControlIDs: slices.Collect(maps.Keys(ac.seen)), Live: len(next.snapshot.candidates), History: len(next.history)}
		verified[next.scope.trust.anchor.ref] = next.scope.trust.anchor
		checked.RecipientReads, checked.RecipientManifests, err = candidateCheckScaleRecipientForTest(ctx, delta, verified, old, next, loc, in.Approval.ExpectedDevice, recipient, b)
		if err != nil {
			return nil, err
		}
		checked.ContinuingReads, checked.ContinuingManifests, err = candidateCheckScaleRecipientForTest(ctx, delta, verified, old, next, loc, continuing.Device, continuing.Identity, b)
		if err != nil {
			return nil, err
		}
		for _, more := range in.AdditionalContinuing {
			reads, manifests, err := candidateCheckScaleRecipientForTest(ctx, delta, verified, old, next, loc, more.Device, more.Identity, b)
			if err != nil {
				return nil, err
			}
			checked.ContinuingReads += reads
			checked.ContinuingManifests += manifests
		}
		return checked, nil
	})
}
func candidateCheckScaleRecipientForTest(ctx context.Context, delta *CandidateDeltaFixtureReader, verified map[nextwire.RecordRef]*AnchorProof, old, next *candidateMembershipContext, loc *CandidateFixtureCut, device nextwire.DeviceID, identity *agefile.HybridIdentity, b CandidateFixtureBudget) (int, int, error) {
	rr, err := delta.candidateSeriesOperation(verified)
	if err != nil {
		return 0, 0, err
	}
	rc := &candidateCountingReader{reader: rr}
	rt := candidateTransitionTrust(old.scope.trust, next.scope.trust.anchor, &loc.Anchor, device)
	member, err := candidateOpenTransitionScope(ctx, rc, rt, identity, b)
	if err != nil {
		return 0, 0, err
	}
	defer member.close()
	if !bytes.Equal(member.key, next.scope.key) || member.rootFingerprint != next.scope.rootFingerprint {
		return 0, 0, artifact.ErrAuthority
	}
	ms, err := candidateSnapshot(ctx, rc, member, rt.anchor, &loc.Snapshot, b)
	if err != nil {
		return 0, 0, err
	}
	if !reflect.DeepEqual(ms.candidates, next.snapshot.candidates) {
		return 0, 0, ErrSnapshotAuditMismatch
	}
	return rc.reads, candidateSeriesManifestReads(rr), nil
}
