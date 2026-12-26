package nexttrust

import (
	"context"
	"crypto/sha256"
	"math"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

type HistoricalCreationStateForTest uint8

const (
	HistoricalCreationBaseUnresolvedForTest HistoricalCreationStateForTest = iota
	HistoricalCreationAnchorInWindowForTest
	HistoricalCreationSuccessorAtHorizonForTest
	HistoricalCreationBehindHorizonReviewForTest
)

type HistoricalSourceEditObservationForTest struct {
	Version                                   nextwire.VersionID
	Material                                  *CandidateFixtureMaterialObservation
	MetadataDigest                            nextwire.Digest
	Creation                                  HistoricalCreationStateForTest
	ObservedCount                             int
	MergeBasePresent                          bool
	CurrentCandidatePresent, CurrentLiveValue bool
}
type HistoricalSourceMaterialObservationForTest struct {
	Edits                        []HistoricalSourceEditObservationForTest
	VerifiedBytes, FetchedChunks uint64
	Tombstones                   int
}

// ObserveHistoricalSourceMaterialForTest independently authenticates
// the exact old direct source, verifies every nonnil edited value in
// full from its own root, and observes only current Snapshot presence
// and creation-anchor horizon eligibility. No plaintext/key/metadata
// survives; no version is applied, no conditional approval is obtained,
// and no result is returned if any edit, budget, chunk or current view
// fails. Non-creation base/observed-version resolution is not proved.
func ObserveHistoricalSourceMaterialForTest(ctx context.Context, source *CandidateDeltaFixtureReader, w *HistoricalControlWitnessForTest, initial *CandidateFixtureInput, current *CandidateScaleAuthorityReceipt, sourceAnchor nextwire.RecordRef, commit CandidateFixtureLocator, b CandidateFixtureBudget, maxPlainBytes uint64) (*HistoricalSourceMaterialObservationForTest, error) {
	return secretmem.Run(func() (*HistoricalSourceMaterialObservationForTest, error) {
		a, err := openHistoricalLateAuditForTest(ctx, source, w, initial, current, b)
		if err != nil {
			return nil, err
		}
		seq := slices.Index(a.p.anchors, sourceAnchor)
		if seq < 0 || !candidateScaleReceiptLocator(&commit, commit.Owner, CandidateFixtureCommitRoot) {
			return nil, ErrReference
		}
		scope, r, anchor, err := a.scoped(ctx, uint64(seq), commit)
		if err != nil {
			return nil, err
		}
		defer scope.close()
		checked, err := candidateCommit(ctx, r, scope, &commit, b)
		if err != nil {
			return nil, err
		}
		defer clearHistoricalFixtureEditsForTest(checked.record.changes.Edits)
		out, err := historicalVerifyAllMaterialForTest(ctx, r, anchor, commit, checked.record.changes.Edits, b, maxPlainBytes)
		if err != nil {
			return nil, err
		}
		if err = a.observeCreationWindow(ctx, uint64(seq), checked.record.changes.Edits, out); err != nil {
			return nil, err
		}
		return out, nil
	})
}

func historicalMaterialBudgetForTest(edits []nextwire.Edit, b CandidateFixtureMaterialBudget, maxPlain uint64) error {
	if b.MaxRequests < 0 || b.MaxPackBytes <= 0 {
		return nextwire.ErrPayloadBudget
	}
	remaining := maxPlain
	for i := range edits {
		value := edits[i].Value
		if value == nil {
			continue
		}
		if b.MaxRequests < 1 {
			return nextwire.ErrPayloadBudget
		}
		b.MaxRequests--
		size := uint64(len(value.Material.Inline))
		if blob := value.Material.Blob; blob != nil {
			size = blob.Size
			chunks := uint64(len(blob.Chunks))
			if chunks > b.MaxChunks || size > b.MaxFetchedBytes {
				return nextwire.ErrPayloadBudget
			}
			b.MaxChunks -= chunks
			b.MaxFetchedBytes -= size
		}
		if size > remaining {
			return nextwire.ErrPayloadBudget
		}
		remaining -= size
	}
	return nil
}
func historicalVerifyAllMaterialForTest(ctx context.Context, r candidateObjectReader, anchor *AnchorProof, commit CandidateFixtureLocator, edits []nextwire.Edit, b CandidateFixtureBudget, maxPlain uint64) (*HistoricalSourceMaterialObservationForTest, error) {
	if err := historicalMaterialBudgetForTest(edits, b.Material, maxPlain); err != nil {
		return nil, err
	}
	out := &HistoricalSourceMaterialObservationForTest{Edits: make([]HistoricalSourceEditObservationForTest, 0, len(edits))}
	material := &candidateMaterialContext{reader: r, budget: b.Material}
	for i := range edits {
		e := &edits[i]
		row := HistoricalSourceEditObservationForTest{Version: nextwire.VersionID{Artifact: e.Artifact, Commit: commit.Owner.Statement}, ObservedCount: len(e.Observed), MergeBasePresent: e.Base != nil}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if e.Value == nil {
			out.Tombstones++
		} else {
			req := &CandidateFixtureMaterialRequest{Version: row.Version, Mode: CandidateMaterialFull, Source: CandidateMaterialReplayRoot}
			src := &candidateMaterialSource{value: e.Value, anchor: anchor, locator: &commit}
			v, err := material.readSelected(ctx, req, src)
			if err != nil {
				return nil, err
			}
			metadata, err := artifact.EncodeBounded(&e.Value.Metadata, b.Payload.MaxBytes)
			if err != nil {
				return nil, err
			}
			row.MetadataDigest = nextwire.Digest(sha256.Sum256(metadata))
			clear(metadata)
			row.Material = v
			out.VerifiedBytes += v.VerifiedBytes
			out.FetchedChunks += v.FetchedChunks
		}
		out.Edits = append(out.Edits, row)
	}
	return out, nil
}
func (a *historicalLateAuditForTest) observeCreationWindow(ctx context.Context, sourceSeq uint64, edits []nextwire.Edit, out *HistoricalSourceMaterialObservationForTest) error {
	if len(edits) != len(out.Edits) {
		return ErrReference
	}
	href := a.latest.ref
	if a.latest.body.Horizon != nil {
		href = *a.latest.body.Horizon
	}
	h := slices.Index(a.p.anchors, href)
	if h < 0 || uint64(h) > a.latest.body.Seq {
		return ErrReference
	}
	loc := a.p.cut.Snapshot
	scope, r, anchor, err := a.scoped(ctx, a.p.value.Sequence, loc)
	if err != nil {
		return err
	}
	defer scope.close()
	snap, err := candidateSnapshot(ctx, r, scope, anchor, &loc, a.b)
	if err != nil {
		return err
	}
	type presence struct{ live bool }
	defer func() {
		for i := range snap.candidates {
			if v := snap.candidates[i].Value; v != nil {
				clear(v.Material.Inline)
				if v.Material.Blob != nil {
					clear(v.Material.Blob.DEK)
				}
			}
		}
	}()
	currentByArtifact := make(map[nextwire.ArtifactID]presence, len(snap.candidates))
	for _, current := range snap.candidates {
		id := current.Version.Artifact
		p := currentByArtifact[id]
		p.live = p.live || current.Value != nil
		currentByArtifact[id] = p
	}
	for i := range edits {
		e, row := &edits[i], &out.Edits[i]
		if e.Create != nil {
			if e.Create.Anchor != a.p.anchors[sourceSeq] || nextwire.CreatedArtifactID(*e.Create) != e.Artifact {
				return ErrReference
			}
			// CDDL 247–250 and next_cut creationAtHorizonImportedTest
			// distinguish a source whose successor is exactly at the
			// retained horizon from an older one. This is only shape:
			// actual coverage/status, writer/base/material proofs are
			// separate requirements, not an authorization.
			if sourceSeq >= uint64(h) {
				row.Creation = HistoricalCreationAnchorInWindowForTest
			} else if sourceSeq+1 == uint64(h) {
				row.Creation = HistoricalCreationSuccessorAtHorizonForTest
			} else {
				row.Creation = HistoricalCreationBehindHorizonReviewForTest
			}
		}
		p, ok := currentByArtifact[e.Artifact]
		row.CurrentCandidatePresent = ok
		row.CurrentLiveValue = p.live
	}
	return nil
}

func TestHistoricalSourceMaterialAggregateBudgetRules(t *testing.T) {
	t.Parallel()
	inline := nextwire.Edit{Value: &nextwire.ArtifactValue{Material: nextwire.ArtifactMaterial{Inline: []byte{1, 2}}}}
	tombstone := nextwire.Edit{}
	b := CandidateFixtureMaterialBudget{MaxRequests: 1, MaxChunks: 0, MaxFetchedBytes: 0, MaxPackBytes: 128}
	if e := historicalMaterialBudgetForTest([]nextwire.Edit{tombstone, inline}, b, 2); e != nil {
		t.Fatal(e)
	}
	if e := historicalMaterialBudgetForTest([]nextwire.Edit{tombstone, inline}, b, 1); e == nil {
		t.Fatal("plaintext bound accepted")
	}
	// Independently check arithmetic guard, even before structural
	// material validation: a declared huge first value consumes the
	// budget; the second must not wrap the aggregate.
	huge := nextwire.Edit{Value: &nextwire.ArtifactValue{Material: nextwire.ArtifactMaterial{Blob: &nextwire.BlobMaterial{Size: math.MaxUint64, Chunks: []nextwire.ObjectID{{1}}}}}}
	small := nextwire.Edit{Value: &nextwire.ArtifactValue{Material: nextwire.ArtifactMaterial{Blob: &nextwire.BlobMaterial{Size: 1, Chunks: []nextwire.ObjectID{{2}}}}}}
	b = CandidateFixtureMaterialBudget{MaxRequests: 2, MaxChunks: 2, MaxFetchedBytes: math.MaxUint64, MaxPackBytes: 128}
	if e := historicalMaterialBudgetForTest([]nextwire.Edit{huge, small}, b, math.MaxUint64); e == nil {
		t.Fatal("aggregate overflow accepted")
	}
}
