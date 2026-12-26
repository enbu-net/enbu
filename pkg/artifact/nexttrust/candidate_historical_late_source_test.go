package nexttrust

import (
	"context"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

type HistoricalLateCoverageStateForTest uint8

const (
	HistoricalLateUnknownForTest HistoricalLateCoverageStateForTest = iota
	HistoricalLatePendingCurrentForTest
	HistoricalLateCoveredForTest
	HistoricalLateHandledForTest
	HistoricalLateUnlistedKnownWindowForTest
)

type HistoricalLateSourceObservationForTest struct {
	SourceAuthenticated bool
	Coverage            HistoricalLateCoverageStateForTest
	CheckedCuts         uint64
	WriterState         HistoricalWriterStateForTest
	WriterPositions     uint64
}

// A read-only extension permits one explicit exact data/coverage root
// beside the selected historical control root. No source listing or
// arbitrary data/other historical root lookup.
type historicalLateReaderForTest struct {
	control *historicalControlReaderForTest
	exact   *candidateOCIReadSession
	extra   CandidateFixtureLocator
}

func (r *historicalLateReaderForTest) Get(ctx context.Context, loc *CandidateFixtureLocator, id nextwire.ObjectID, maxBytes int) ([]byte, error) {
	if loc != nil && *loc == r.extra {
		return r.exact.Get(ctx, loc, id, maxBytes)
	}
	return r.control.Get(ctx, loc, id, maxBytes)
}
func (r *historicalLateReaderForTest) candidateCanBatch() bool { return r.control.candidateCanBatch() }
func (r *historicalLateReaderForTest) candidateBatch(ctx context.Context, loc *CandidateFixtureLocator, ids []nextwire.ObjectID, maxBytes int) ([][]byte, error) {
	if !r.candidateCanBatch() {
		return nil, ErrHandoverUnsupported
	}
	if loc == nil || *loc != r.control.witness.owners[r.control.target] {
		return nil, ErrReference
	}
	return candidateParallelObjects(ctx, r, loc, ids, maxBytes)
}

type historicalLateAuditForTest struct {
	w       *HistoricalControlWitnessForTest
	p       *candidateScaleAuthorityReceipt
	initial *CandidateFixtureInput
	trust   *candidateInitialTrust
	latest  *AnchorProof
	session *candidateOCIReadSession
	b       CandidateFixtureBudget
}

func openHistoricalLateAuditForTest(ctx context.Context, source *CandidateDeltaFixtureReader, w *HistoricalControlWitnessForTest, initial *CandidateFixtureInput, current *CandidateScaleAuthorityReceipt, b CandidateFixtureBudget) (*historicalLateAuditForTest, error) {
	if source == nil || w == nil || initial == nil || !current.valid() || w.source != source || w.proof != current.proof {
		return nil, ErrCandidatePinIdentity
	}
	p := current.proof
	if !slices.Equal(w.owners, p.owners) {
		return nil, ErrCandidatePinLink
	}
	base, err := source.openScaleOperation(p, nil)
	if err != nil {
		return nil, err
	}
	trust, err := checkHistoricalInitialForTest(ctx, base, initial, p, b)
	if err != nil {
		return nil, err
	}
	session := candidateExactOCISession(base)
	if session == nil {
		return nil, artifact.ErrInvalid
	}
	latest, err := readHistoricalAnchorForTest(ctx, session, trust, p, p.value.Sequence, b)
	if err != nil {
		return nil, err
	}
	return &historicalLateAuditForTest{w: w, p: p, initial: initial, trust: trust, latest: latest, session: session, b: b}, nil
}
func (a *historicalLateAuditForTest) scoped(ctx context.Context, seq uint64, extra CandidateFixtureLocator) (*candidateAuthenticatedScope, *historicalLateReaderForTest, *AnchorProof, error) {
	anchor, err := readHistoricalAnchorForTest(ctx, a.session, a.trust, a.p, seq, a.b)
	if err != nil {
		return nil, nil, nil, err
	}
	ctl := &historicalControlReaderForTest{witness: a.w, reader: a.session, target: seq}
	r := &historicalLateReaderForTest{control: ctl, exact: a.session, extra: extra}
	trust := candidateTransitionTrust(a.trust, anchor, &a.w.owners[seq], a.trust.device)
	var scope *candidateAuthenticatedScope
	if seq == 0 {
		scope, err = candidateOpenScope(ctx, r, trust, a.initial.Identity, a.b)
	} else {
		scope, err = candidateOpenTransitionScope(ctx, r, trust, a.initial.Identity, a.b)
	}
	if err != nil {
		return nil, nil, nil, err
	}
	return scope, r, anchor, nil
}
func (a *historicalLateAuditForTest) sourceSigner(ctx context.Context, seq uint64, loc CandidateFixtureLocator) (nextwire.DeviceID, error) {
	if !candidateScaleReceiptLocator(&loc, loc.Owner, CandidateFixtureCommitRoot) {
		return nextwire.DeviceID{}, ErrReference
	}
	scope, r, _, err := a.scoped(ctx, seq, loc)
	if err != nil {
		return nextwire.DeviceID{}, err
	}
	defer scope.close()
	c, err := candidateCommit(ctx, r, scope, &loc, a.b)
	if err != nil {
		return nextwire.DeviceID{}, err
	}
	// candidateCommit currently accepts only direct edits, verifying
	// exact Commit signature and decrypted Changes, never an Origin.
	return c.record.author, nil
}
func (a *historicalLateAuditForTest) coverageLocators(supplied []CandidateFixtureLocator) (map[uint64]CandidateFixtureLocator, error) {
	if len(supplied) > len(a.p.anchors) {
		return nil, nextwire.ErrPayloadBudget
	}
	bySeq := make(map[uint64]CandidateFixtureLocator, len(supplied))
	for i := range supplied {
		loc := &supplied[i]
		seq := slices.Index(a.p.anchors, loc.Owner)
		if seq < 0 || !candidateScaleReceiptLocator(loc, loc.Owner, CandidateFixtureCoverageRoot) {
			return nil, ErrReference
		}
		if uint64(seq) == a.p.value.Sequence && *loc != a.p.cut.Coverage {
			return nil, ErrReference
		}
		if _, ok := bySeq[uint64(seq)]; ok {
			return nil, ErrReference
		}
		bySeq[uint64(seq)] = *loc
	}
	return bySeq, nil
}
func (a *historicalLateAuditForTest) coverage(ctx context.Context, sourceSeq uint64, id nextwire.StatementID, supplied []CandidateFixtureLocator, out *HistoricalLateSourceObservationForTest) error {
	locs, err := a.coverageLocators(supplied)
	if err != nil {
		return err
	}
	pin := a.latest.body.Seq
	if sourceSeq == pin {
		out.Coverage = HistoricalLatePendingCurrentForTest
		return nil
	}
	href := a.latest.ref
	if a.latest.body.Horizon != nil {
		href = *a.latest.body.Horizon
	}
	horizon := slices.Index(a.p.anchors, href)
	if horizon < 0 || uint64(horizon) > pin {
		return ErrReference
	}
	if sourceSeq+1 < uint64(horizon) {
		// Even if a caller or provider kept old coverage bytes, the
		// current signed horizon means this status is unknown.
		return nil
	}
	// Re-read every actual retained signed Anchor needed by the window.
	var path []*AnchorProof
	for seq := int(pin); seq >= horizon; seq-- {
		cut, e := readHistoricalAnchorForTest(ctx, a.session, a.trust, a.p, uint64(seq), a.b)
		if e != nil {
			return e
		}
		path = append(path, cut)
	}
	window, err := CheckSameTermCoverageWindow(a.latest, path, len(a.p.anchors))
	if err != nil || !window.valid() {
		return ErrReference
	}
	made := a.p.verified[a.p.anchors[sourceSeq]]
	if got, e := ObserveSuppliedCoverage(window, made, id, nil); e != nil || got != CoverageAwaitingPayload {
		return ErrReference
	}
	state := HistoricalLateUnlistedKnownWindowForTest
	for seq := sourceSeq + 1; seq <= pin; seq++ {
		loc, ok := locs[seq]
		if !ok {
			return ErrReference
		}
		scope, r, cut, e := a.scoped(ctx, seq, loc)
		if e != nil {
			return e
		}
		delta, e := candidateCutCoverage(ctx, r, scope, cut, &loc, a.b)
		scope.close()
		if e != nil {
			return e
		}
		state, e = observeHistoricalLateDeltaForTest(state, delta, id, seq == sourceSeq+1)
		if e != nil {
			return e
		}
		out.CheckedCuts++
	}
	out.Coverage = state
	return nil
}
func observeHistoricalLateDeltaForTest(state HistoricalLateCoverageStateForTest, d *nextwire.CoverageDelta, id nextwire.StatementID, successor bool) (HistoricalLateCoverageStateForTest, error) {
	covered := d.ContainsCovered(id)
	handled := slices.Contains(d.Handles, id)
	// Covered is tied to the source's immediate successor. Handles
	// belongs to later cuts. Duplicate/conflicting certification is
	// unresolved here, not a permission or deletion result.
	if covered {
		if !successor || handled || state != HistoricalLateUnlistedKnownWindowForTest {
			return HistoricalLateUnknownForTest, ErrReference
		}
		return HistoricalLateCoveredForTest, nil
	}
	if handled {
		if successor || state != HistoricalLateUnlistedKnownWindowForTest {
			return HistoricalLateUnknownForTest, ErrReference
		}
		return HistoricalLateHandledForTest, nil
	}
	return state, nil
}

// Direct signed old source/coverage observation only. No source material
// readback, observed-base resolution, replay, import or permission proof.
// Coverage and writer continuity remain separately typed observations.
func ObserveHistoricalLateSourceForTest(ctx context.Context, source *CandidateDeltaFixtureReader, w *HistoricalControlWitnessForTest, initial *CandidateFixtureInput, current *CandidateScaleAuthorityReceipt, sourceAnchor nextwire.RecordRef, commit CandidateFixtureLocator, coverage []CandidateFixtureLocator, b CandidateFixtureBudget) (*HistoricalLateSourceObservationForTest, error) {
	out, _, err := observeHistoricalLateSourceWithSignerForTest(ctx, source, w, initial, current, sourceAnchor, commit, coverage, b)
	return out, err
}
func observeHistoricalLateSourceWithSignerForTest(ctx context.Context, source *CandidateDeltaFixtureReader, w *HistoricalControlWitnessForTest, initial *CandidateFixtureInput, current *CandidateScaleAuthorityReceipt, sourceAnchor nextwire.RecordRef, commit CandidateFixtureLocator, coverage []CandidateFixtureLocator, b CandidateFixtureBudget) (*HistoricalLateSourceObservationForTest, nextwire.DeviceID, error) {
	type authenticated struct {
		out           *HistoricalLateSourceObservationForTest
		signer        nextwire.DeviceID
		coverageError error
	}
	got, err := secretmem.Run(func() (*authenticated, error) {
		audit, e := openHistoricalLateAuditForTest(ctx, source, w, initial, current, b)
		if e != nil {
			return nil, e
		}
		at := slices.Index(audit.p.anchors, sourceAnchor)
		if at < 0 {
			return nil, ErrCandidatePinLink
		}
		signer, e := audit.sourceSigner(ctx, uint64(at), commit)
		if e != nil {
			return nil, e
		}
		out := &HistoricalLateSourceObservationForTest{SourceAuthenticated: true}
		e = audit.coverage(ctx, uint64(at), commit.Owner.Statement, coverage, out)
		return &authenticated{out: out, signer: signer, coverageError: e}, nil
	})
	if err != nil {
		return nil, nextwire.DeviceID{}, err
	}
	if got.coverageError != nil {
		return got.out, got.signer, got.coverageError
	}
	role, err := ObserveHistoricalWriterContinuityForTest(ctx, source, w, initial, current, sourceAnchor, got.signer, got.signer, b)
	if role != nil {
		got.out.WriterState = role.State
		got.out.WriterPositions = role.Checked
	}
	return got.out, got.signer, err
}

func TestHistoricalLateCoverageObservationRules(t *testing.T) {
	t.Parallel()
	id := nextwire.StatementID{1}
	no := &nextwire.CoverageDelta{Covered: []nextwire.StatementID{}, Handles: []nextwire.StatementID{}}
	covered := &nextwire.CoverageDelta{Covered: []nextwire.StatementID{id}, Handles: []nextwire.StatementID{}}
	handled := &nextwire.CoverageDelta{Covered: []nextwire.StatementID{}, Handles: []nextwire.StatementID{id}}
	unknown := HistoricalLateUnlistedKnownWindowForTest
	if out, e := observeHistoricalLateDeltaForTest(unknown, no, id, true); e != nil || out != unknown {
		t.Fatal(out, e)
	}
	if out, e := observeHistoricalLateDeltaForTest(unknown, covered, id, true); e != nil || out != HistoricalLateCoveredForTest {
		t.Fatal(out, e)
	}
	if out, e := observeHistoricalLateDeltaForTest(unknown, handled, id, false); e != nil || out != HistoricalLateHandledForTest {
		t.Fatal(out, e)
	}
	for _, c := range []struct {
		state     HistoricalLateCoverageStateForTest
		d         *nextwire.CoverageDelta
		successor bool
	}{
		{unknown, covered, false}, {unknown, handled, true}, {HistoricalLateCoveredForTest, handled, false}, {HistoricalLateHandledForTest, handled, false},
	} {
		if out, e := observeHistoricalLateDeltaForTest(c.state, c.d, id, c.successor); e == nil || out != HistoricalLateUnknownForTest {
			t.Fatal("ambiguous history accepted", out, e)
		}
	}
}
