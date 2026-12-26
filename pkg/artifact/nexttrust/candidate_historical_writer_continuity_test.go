package nexttrust

import (
	"context"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type HistoricalWriterStateForTest uint8

const (
	HistoricalWriterUnknownForTest HistoricalWriterStateForTest = iota
	HistoricalWriterRightAbsentForTest
	HistoricalWriterReviewForTest
	HistoricalWriterContinuousKnownChainForTest
)

type HistoricalWriterContinuityForTest struct {
	State        HistoricalWriterStateForTest
	Checked      uint64
	StopSequence uint64
}

// ObserveHistoricalWriterContinuityForTest explicitly checks every
// Anchor in this bounded, verified same-term chain for the supplied
// signer and claimed original-author IDs. It returns only an
// observation: no signed source Commit, coverage, base resolution,
// newest provider view, approval or import is proved.
// A missing historical role is Unknown; a changed approval/person
// needs review even if every observed role is a writer.
func ObserveHistoricalWriterContinuityForTest(ctx context.Context, source *CandidateDeltaFixtureReader, w *HistoricalControlWitnessForTest, initial *CandidateFixtureInput, current *CandidateScaleAuthorityReceipt, anchor nextwire.RecordRef, signer, author nextwire.DeviceID, b CandidateFixtureBudget) (*HistoricalWriterContinuityForTest, error) {
	out := &HistoricalWriterContinuityForTest{}
	if w == nil || source == nil || initial == nil || !current.valid() || w.source != source || w.proof != current.proof || signer == (nextwire.DeviceID{}) || author == (nextwire.DeviceID{}) {
		return out, ErrCandidatePinIdentity
	}
	p := current.proof
	at := slices.Index(p.anchors, anchor)
	if at < 0 || !slices.Equal(w.owners, p.owners) {
		return out, ErrCandidatePinLink
	}
	devices := []nextwire.DeviceID{signer}
	if author != signer {
		devices = append(devices, author)
	}
	baseline := make(map[nextwire.DeviceID]historicalRoleEvidenceForTest, len(devices))
	for i := at; i < len(p.anchors); i++ {
		out.StopSequence = uint64(i)
		for _, d := range devices {
			evidence, err := readHistoricalRoleEvidenceForTest(ctx, source, w, initial, current, p.anchors[i], d, b)
			if err != nil {
				return out, err
			}
			if !evidence.role.Writer {
				out.State = HistoricalWriterRightAbsentForTest
				return out, nil
			}
			if previous, ok := baseline[d]; ok {
				if !sameHistoricalRoleApprovalForTest(&previous, evidence) {
					out.State = HistoricalWriterReviewForTest
					return out, nil
				}
			} else {
				baseline[d] = *evidence
			}
		}
		out.Checked++
	}
	out.State = HistoricalWriterContinuousKnownChainForTest
	return out, nil
}

// An authenticated writer observation with a changed approval or
// person cannot establish uninterrupted rights across the chain.
func sameHistoricalRoleApprovalForTest(a, b *historicalRoleEvidenceForTest) bool {
	return a.person == b.person && a.approval == b.approval
}
func TestHistoricalControlApprovalChangeNeedsReview(t *testing.T) {
	t.Parallel()
	old := historicalRoleEvidenceForTest{role: HistoricalControlRoleForTest{Writer: true}, person: nextwire.PersonID{1}, approval: nextwire.ApprovalID{2}}
	x := old
	if !sameHistoricalRoleApprovalForTest(&old, &x) {
		t.Fatal("unchanged evidence differs")
	}
	x.approval[0] ^= 1
	if sameHistoricalRoleApprovalForTest(&old, &x) {
		t.Fatal("approval change accepted")
	}
	x = old
	x.person[0] ^= 1
	if sameHistoricalRoleApprovalForTest(&old, &x) {
		t.Fatal("person change accepted")
	}
}
