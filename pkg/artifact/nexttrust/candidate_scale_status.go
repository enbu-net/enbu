package nexttrust

import (
	"context"
	"maps"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

// CandidateScaleStatus reports the exact *pinned* actual verified state,
// not the latest provider head, decrypted names, raw material, or key
// access for another device. Counts are checked against actual current
// Snapshot and history index; no receipt fields alone prove readability.
type CandidateScaleStatus struct {
	Pin           CandidatePinValue
	KeyGeneration uint64
	Live          []nextwire.VersionID
	Tombstones    int
	HistoryPages  int
	RekeyPending  bool
}

// The selected operation contract is closed to external implementations:
// concrete candidate routing validates actual prior owner roots before
// starting a fresh reader. Future real provider adapter must meet this
// boundary rather than obtaining authority through a caller boolean.
type candidateScaleOperationSource interface {
	openScaleOperation(prior *candidateScaleAuthorityReceipt, next *CandidateFixtureLocator) (candidateObjectReader, error)
}

func (r *CandidateDeltaFixtureReader) openScaleOperation(prior *candidateScaleAuthorityReceipt, next *CandidateFixtureLocator) (candidateObjectReader, error) {
	if err := candidateValidateScaleRoutes(r, prior, next); err != nil {
		return nil, err
	}
	return r.candidateSeriesOperation(maps.Clone(prior.verified))
}
func ReadCandidateScaleAuthorityStatus(ctx context.Context, source *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, b CandidateFixtureBudget) (*CandidateScaleStatus, error) {
	if source == nil || initial == nil || !prior.valid() {
		return nil, artifact.ErrInvalid
	}
	return readCandidateScaleAuthorityStatus(ctx, source, initial, prior.proof, b)
}
func readCandidateScaleAuthorityStatus(ctx context.Context, source candidateScaleOperationSource, initial *CandidateFixtureInput, prior *candidateScaleAuthorityReceipt, b CandidateFixtureBudget) (*CandidateScaleStatus, error) {
	return secretmem.Run(func() (*CandidateScaleStatus, error) {
		r, err := source.openScaleOperation(prior, nil)
		if err != nil {
			return nil, err
		}
		current, err := candidateReopenScaleAuthorityReceipt(ctx, r, initial, prior, b)
		if err != nil {
			return nil, err
		}
		defer current.scope.close()
		out := &CandidateScaleStatus{Pin: prior.value, Live: make([]nextwire.VersionID, 0, len(current.snapshot.candidates)), KeyGeneration: current.scope.trust.anchor.body.Keys.Generation, HistoryPages: len(current.history), RekeyPending: current.rekey.pending()}
		for i := range current.snapshot.candidates {
			v := &current.snapshot.candidates[i]
			if v.Value == nil {
				out.Tombstones++
				continue
			}
			out.Live = append(out.Live, v.Version)
		}
		// Use a detached slice; no decrypted material/metadata/keys are
		// returned by this status DTO.
		return out, nil
	})
}
