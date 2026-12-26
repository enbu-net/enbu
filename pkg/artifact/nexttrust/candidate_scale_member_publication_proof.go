package nexttrust

import (
	"context"
	"slices"
	"sync"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type candidateMemberPublicationReader struct {
	base          *candidateDeltaSession
	pending       *CandidateFixtureReader // only checked before publication
	loc           CandidateFixtureLocator
	expectedCount int
	mu            sync.Mutex
	seen          map[nextwire.ObjectID]bool
}

func candidateOpenMemberPublicationReader(base *candidateDeltaSession, p *PreparedScaleMemberPublication, b CandidateCreationBudget, published bool) (*candidateMemberPublicationReader, error) {
	// Reconstruct exact descriptor/root identity from immutable checked
	// ciphertext on every invocation. No pending byte substitutes remote.
	pending, locs, err := BuildCandidateFixtureReader([]CandidateFixtureBundle{p.plan.Bundle}, CandidateFixtureReaderBudget{MaxRoots: 1, MaxObjects: b.MaxChunks + 2, MaxBytes: b.MaxPlanBytes})
	if err != nil {
		return nil, err
	}
	if locs[0] != p.plan.Locator {
		return nil, ErrReference
	}
	r := &candidateMemberPublicationReader{base: base, loc: locs[0], expectedCount: len(pending.roots[locs[0]].objects), seen: make(map[nextwire.ObjectID]bool)}
	if !published {
		r.pending = pending
		return r, nil
	}
	s, ok := base.reader.(*candidateOCIReadSession)
	if !ok {
		return nil, artifact.ErrInvalid
	}
	encoded, err := EncodeCandidateOCIFixtureRoot(&p.plan.Bundle, &r.loc, s.source.budget)
	if err != nil {
		return nil, err
	}
	if s.source.bindings[r.loc] != encoded.Binding.Manifest {
		return nil, ErrReference
	}
	return r, nil
}
func (r *candidateMemberPublicationReader) Get(ctx context.Context, loc *CandidateFixtureLocator, id nextwire.ObjectID, maxBytes int) ([]byte, error) {
	if loc == nil {
		return nil, artifact.ErrInvalid
	}
	if *loc != r.loc {
		return r.base.Get(ctx, loc, id, maxBytes)
	}
	var raw []byte
	var err error
	if r.pending != nil {
		raw, err = r.pending.Get(ctx, loc, id, maxBytes)
	} else {
		raw, err = r.base.Get(ctx, loc, id, maxBytes)
	}
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	r.seen[id] = true
	r.mu.Unlock()
	return raw, nil
}
func (r *candidateMemberPublicationReader) complete() error {
	if len(r.seen) != r.expectedCount {
		return ErrCandidateIssuanceInventory
	}
	if r.pending != nil {
		return nil
	}
	s, ok := r.base.reader.(*candidateOCIReadSession)
	if !ok {
		return artifact.ErrInvalid
	}
	descs := s.manifests[r.loc]
	if len(descs) != r.expectedCount {
		return ErrCandidateIssuanceInventory
	}
	for id := range descs {
		if !r.seen[id] {
			return ErrCandidateIssuanceInventory
		}
	}
	return nil
}
func (r *candidateMemberPublicationReader) candidateCanBatch() bool {
	return r.base.candidateCanBatch()
}
func (r *candidateMemberPublicationReader) candidateBatch(ctx context.Context, loc *CandidateFixtureLocator, ids []nextwire.ObjectID, limit int) ([][]byte, error) {
	if !r.candidateCanBatch() {
		return nil, ErrHandoverUnsupported
	}
	return candidateParallelObjects(ctx, r, loc, ids, limit)
}

func candidateVerifyMemberPublication(ctx context.Context, reader candidateObjectReader, scope *candidateAuthenticatedScope, w *CandidateScaleMemberWriterWitness, p *PreparedScaleMemberPublication, b CandidateCreationBudget) error {
	prior, err := candidateOpenMemberWriterReplay(ctx, reader, scope, &w.snapshot, p.selected, b.Fixture)
	if err != nil {
		return err
	}
	defer prior.close()
	// One new actual exact envelope and signed encrypted Changes.
	raw, err := candidateCommit(ctx, reader, scope, &p.plan.Locator, b.Fixture)
	if err != nil {
		return err
	}
	rec := &raw.record
	defer candidateClearMemberEdits(rec.changes.Edits)
	if !rec.valid() || rec.ref != p.plan.Commit || rec.author != p.device || rec.changes.Origin != nil || len(rec.changes.Edits) != len(p.plan.Versions) {
		return ErrReference
	}
	bases, err := candidateMemberPublicationBases(scope, rec, p)
	if err != nil {
		return err
	}
	if err = candidateMemberWriterReplayAllowance(prior.core, bases); err != nil {
		return err
	}
	material := &candidateMaterialContext{reader: reader, budget: b.Fixture.Material}
	if err = candidateCheckMemberWriterBasesWithContext(ctx, scope, prior, bases, material); err != nil {
		return err
	}
	records := slices.Concat(prior.records, []*replayRecord{rec})
	core, err := replayEpochCore(scope.trust.anchor, prior.snapshot.candidates, records, b.Fixture.Replay)
	if err != nil {
		return err
	}
	if len(core.applied) != len(records) {
		return ErrCandidateCoverageMismatch
	}
	return candidateCheckMemberPublicationValues(ctx, scope, rec, &p.plan.Locator, material, b)
}

func candidateMemberPublicationBases(scope *candidateAuthenticatedScope, rec *replayRecord, p *PreparedScaleMemberPublication) ([]CandidateMemberEdit, error) {
	bases := make([]CandidateMemberEdit, len(rec.changes.Edits))
	for i, e := range rec.changes.Edits {
		v := p.plan.Versions[i]
		if v.Commit != rec.ref.Statement || v.Artifact != e.Artifact || e.Base != nil || e.Value != nil && e.Value.Metadata.Merge != nextwire.MergeOpaque {
			return nil, ErrReference
		}
		if e.Create != nil {
			if e.Create.Anchor != scope.trust.anchor.ref || len(e.Observed) != 0 || e.Value == nil {
				return nil, ErrReference
			}
			bases[i] = CandidateMemberEdit{Kind: CandidateMemberCreate}
			continue
		}
		if len(e.Observed) != 1 || e.Observed[0].Artifact != e.Artifact {
			return nil, ErrReference
		}
		kind := CandidateMemberReplace
		if e.Value == nil {
			kind = CandidateMemberDelete
		}
		bases[i] = CandidateMemberEdit{Kind: kind, Artifact: e.Artifact, Observed: e.Observed}
	}
	return bases, nil
}

func candidateCheckMemberPublicationValues(ctx context.Context, scope *candidateAuthenticatedScope, rec *replayRecord, loc *CandidateFixtureLocator, material *candidateMaterialContext, b CandidateCreationBudget) error {
	if b.MaxMaterialBytes < 0 || b.MaxChunks < 0 {
		return nextwire.ErrPayloadBudget
	}
	remainingBytes := uint64(b.MaxMaterialBytes)
	remainingChunks := uint64(b.MaxChunks)
	for _, e := range rec.changes.Edits {
		if e.Value == nil {
			continue
		}
		if material.budget.MaxRequests < 1 {
			return nextwire.ErrPayloadBudget
		}
		material.budget.MaxRequests--
		v := nextwire.VersionID{Artifact: e.Artifact, Commit: rec.ref.Statement}
		got, err := material.readSelected(ctx, &CandidateFixtureMaterialRequest{Version: v, Mode: CandidateMaterialFull, Source: CandidateMaterialReplayRoot}, &candidateMaterialSource{value: e.Value, anchor: scope.trust.anchor, locator: loc})
		if err != nil {
			return err
		}
		if got.VerifiedBytes > remainingBytes || got.FetchedChunks > remainingChunks {
			return nextwire.ErrPayloadBudget
		}
		remainingBytes -= got.VerifiedBytes
		remainingChunks -= got.FetchedChunks
	}
	return nil
}
