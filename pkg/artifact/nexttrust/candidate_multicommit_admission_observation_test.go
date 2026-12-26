package nexttrust

import (
	"context"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

type MultiScaleHistoryEditForTest struct {
	Artifact  nextwire.ArtifactID
	Operation string
}
type MultiScaleHistoryGroupForTest struct {
	Commit    nextwire.StatementID
	Author    nextwire.DeviceID
	EditCount uint64
	Edits     []MultiScaleHistoryEditForTest
}
type MultiScaleCutHistoryForTest struct {
	Covered  []nextwire.StatementID
	Groups   []MultiScaleHistoryGroupForTest
	Omitted  uint64
	Pages    int
	Under    nextwire.RecordRef
	Sequence uint64
}

// InspectMultiScaleCutHistoryForTest independently selects actual
// published current Coverage and the one newest page beneath the
// current Snapshot's encrypted index. It decrypts the summary only
// as the continuing old authority and verifies it does not open with
// the new scope key. No plaintext material/keys or writes.
func InspectMultiScaleCutHistoryForTest(ctx context.Context, source *CandidateDeltaFixtureReader, w *HistoricalControlWitnessForTest, initial *CandidateFixtureInput, current *CandidateScaleAuthorityReceipt, b CandidateFixtureBudget) (*MultiScaleCutHistoryForTest, error) {
	return secretmem.Run(func() (*MultiScaleCutHistoryForTest, error) {
		a, err := openHistoricalLateAuditForTest(ctx, source, w, initial, current, b)
		if err != nil {
			return nil, err
		}
		seq := a.p.value.Sequence
		if seq == 0 {
			return nil, ErrReference
		}
		loc := a.p.cut.Snapshot
		now, r, anchor, err := a.scoped(ctx, seq, loc)
		if err != nil {
			return nil, err
		}
		defer now.close()
		covRead := *r
		covRead.extra = a.p.cut.Coverage
		cov, err := candidateCutCoverage(ctx, &covRead, now, anchor, &a.p.cut.Coverage, b)
		if err != nil {
			return nil, err
		}
		if len(cov.Handles) != 0 {
			return nil, ErrHandoverUnsupported
		}
		ids, _, err := candidateMembershipHistoryIndex(ctx, r, now, &loc, b)
		if err != nil {
			return nil, err
		}
		if len(ids) == 0 {
			return nil, ErrCandidateHistoryMismatch
		}
		page, err := candidateFetchPack(ctx, r, &loc, anchor, ids[len(ids)-1], nextwire.HistoryPage, b.MaxPackBytes)
		if err != nil {
			return nil, err
		}
		old, _, prev, err := a.scoped(ctx, seq-1, loc)
		if err != nil {
			return nil, err
		}
		defer old.close()
		if err = candidateRejectOtherKey(page, now, b); err != nil {
			return nil, err
		}
		limit := min(b.Payload.MaxBytes, candidateHistoryPageBytes)
		plain, err := candidateOpenPack(page, old.key, limit)
		if err != nil {
			return nil, err
		}
		defer clear(plain)
		var got candidateFirstHistoryPage
		if err = artifact.DecodeBounded(plain, &got, limit); err != nil {
			return nil, err
		}
		if got.Under != prev.ref || got.Seq != seq || got.Term != anchor.grant.body.Term {
			return nil, ErrCandidateHistoryMismatch
		}
		out := &MultiScaleCutHistoryForTest{Covered: cov.Covered, Omitted: got.Omitted, Pages: len(ids), Under: got.Under, Sequence: got.Seq, Groups: make([]MultiScaleHistoryGroupForTest, 0, len(got.Groups))}
		for _, g := range got.Groups {
			row := MultiScaleHistoryGroupForTest{Commit: g.Commit, Author: g.Author, EditCount: g.EditCount}
			for _, e := range g.Edits {
				row.Edits = append(row.Edits, MultiScaleHistoryEditForTest{Artifact: e.Artifact, Operation: e.Operation})
			}
			out.Groups = append(out.Groups, row)
		}
		return out, nil
	})
}

type MultiScaleRecipientForTest struct {
	Live                      []nextwire.VersionID
	Tombstones                []nextwire.VersionID
	Material                  []CandidateFixtureMaterialObservation
	HistoryPageDenied         bool
	HistorySameAudienceGroups int
}

// InspectMultiScaleRecipientForTest independently opens current
// published Snapshot/material using only the recipient's private
// identity and a public initial trust description plus the exact
// accepted pin. No authority private identity is accepted.
func InspectMultiScaleRecipientForTest(ctx context.Context, source *CandidateDeltaFixtureReader, public *CandidateFixtureInput, current *CandidateScaleAuthorityReceipt, device nextwire.DeviceID, identity *agefile.HybridIdentity, versions []nextwire.VersionID, b CandidateFixtureBudget) (*MultiScaleRecipientForTest, error) {
	return inspectScaleRecipientForTest(ctx, source, public, current, device, identity, versions, b, false)
}

// InspectOrdinaryScaleRecipientForTest uses the actual continuing non-author
// recipient identity to open the new same-audience history page.
func InspectOrdinaryScaleRecipientForTest(ctx context.Context, source *CandidateDeltaFixtureReader, public *CandidateFixtureInput, current *CandidateScaleAuthorityReceipt, device nextwire.DeviceID, identity *agefile.HybridIdentity, versions []nextwire.VersionID, b CandidateFixtureBudget) (*MultiScaleRecipientForTest, error) {
	return inspectScaleRecipientForTest(ctx, source, public, current, device, identity, versions, b, true)
}
func inspectScaleRecipientForTest(ctx context.Context, source *CandidateDeltaFixtureReader, public *CandidateFixtureInput, current *CandidateScaleAuthorityReceipt, device nextwire.DeviceID, identity *agefile.HybridIdentity, versions []nextwire.VersionID, b CandidateFixtureBudget, sameAudience bool) (*MultiScaleRecipientForTest, error) {
	if source == nil || !current.valid() || public == nil || public.Identity != nil || identity == nil || len(versions) > b.Material.MaxRequests {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*MultiScaleRecipientForTest, error) {
		p := current.proof
		r, err := source.openScaleOperation(p, nil)
		if err != nil {
			return nil, err
		}
		t, err := checkCandidatePublicInitialTrust(ctx, r, public, b)
		if err != nil {
			return nil, err
		}
		if t.anchor.ref != p.anchors[0] || t.grant.ref != p.value.Grant || t.grant.root.ref != p.value.Root || public.PathMode != p.pathMode || public.Device != p.value.Device {
			return nil, ErrCandidatePinIdentity
		}
		anchor, err := readHistoricalAnchorForTest(ctx, r, t, p, p.value.Sequence, b)
		if err != nil {
			return nil, err
		}
		rt := candidateTransitionTrust(t, anchor, &p.cut.Anchor, device)
		scope, err := candidateOpenTransitionScope(ctx, r, rt, identity, b)
		if err != nil {
			return nil, err
		}
		defer scope.close()
		snap, err := candidateSnapshot(ctx, r, scope, anchor, &p.cut.Snapshot, b)
		if err != nil {
			return nil, err
		}
		defer clearHistoricalBaseSnapshotForTest(snap.candidates)
		out := &MultiScaleRecipientForTest{Live: []nextwire.VersionID{}, Material: []CandidateFixtureMaterialObservation{}}
		for _, v := range snap.candidates {
			if v.Value == nil {
				out.Tombstones = append(out.Tombstones, v.Version)
			} else {
				out.Live = append(out.Live, v.Version)
			}
		}
		material := &candidateMaterialContext{reader: r, budget: b.Material}
		for _, id := range versions {
			v := candidateFindVersion(snap.candidates, id)
			if v == nil || v.Value == nil {
				return nil, ErrCandidateMaterialUnavailable
			}
			if material.budget.MaxRequests < 1 {
				return nil, nextwire.ErrPayloadBudget
			}
			material.budget.MaxRequests--
			req := &CandidateFixtureMaterialRequest{Version: id, Mode: CandidateMaterialFull, Source: CandidateMaterialSuccessorRoot}
			src := &candidateMaterialSource{value: v.Value, anchor: anchor, locator: &p.cut.Snapshot}
			got, err := material.readSelected(ctx, req, src)
			if err != nil {
				return nil, err
			}
			out.Material = append(out.Material, *got)
		}
		ids, _, err := candidateMembershipHistoryIndex(ctx, r, scope, &p.cut.Snapshot, b)
		if err != nil {
			return nil, err
		}
		if len(ids) == 0 {
			return nil, ErrCandidateHistoryMismatch
		}
		page, err := candidateFetchPack(ctx, r, &p.cut.Snapshot, anchor, ids[len(ids)-1], nextwire.HistoryPage, b.MaxPackBytes)
		if err != nil {
			return nil, err
		}
		if sameAudience {
			limit := min(b.Payload.MaxBytes, candidateHistoryPageBytes)
			plain, err := candidateOpenPack(page, scope.key, limit)
			if err != nil {
				return nil, err
			}
			defer clear(plain)
			var h candidateFirstHistoryPage
			if err = artifact.DecodeBounded(plain, &h, limit); err != nil {
				return nil, err
			}
			if p.value.Sequence == 0 || h.Seq != p.value.Sequence || h.Under != p.anchors[p.value.Sequence-1] {
				return nil, ErrCandidateHistoryMismatch
			}
			out.HistorySameAudienceGroups = len(h.Groups)
			return out, nil
		}
		if err = candidateRejectOtherKey(page, scope, b); err != nil {
			return nil, err
		}
		out.HistoryPageDenied = true
		return out, nil
	})
}
