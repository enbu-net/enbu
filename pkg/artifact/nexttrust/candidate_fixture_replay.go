package nexttrust

import (
	"context"
	"crypto/sha256"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

// CandidateFixtureReplayResult is only the result of the specified
// isolated candidate-format fixture. No operation persists a pin,
// mutates storage, imports an old edit or activates the product. Only
// explicitly requested material reads verify bytes; routine replay only
// authenticates the material descriptors.
type CandidateFixtureReplayResult struct {
	Live                 []nextwire.VersionID
	Applied              []nextwire.StatementID
	Pending              []ReplayCommitObservation
	Tombstones           []nextwire.VersionID
	ViewDigest           nextwire.SnapshotDigest
	CheckedSuccessor     *nextwire.RecordRef
	BootstrapRosterPages int // all pages of initial emergency commitment
	RoleRosterPages      int // selected-page actual reads, one per distinct role
	RoleTreeObjects      int
	ReaderHPKEOpens      int
	IndexedPathLoads     int
	IndexedPathPageLoads int
	IndexedPathBatches   int
	MaterialReads        []CandidateFixtureMaterialObservation
}

type candidateAuthenticatedSnapshot struct {
	scope      *candidateAuthenticatedScope
	candidates []nextwire.SnapshotCandidate
	pack       *nextwire.Pack
}
type candidateAuthenticatedCommit struct {
	scope  *candidateAuthenticatedScope
	record replayRecord
}

// RunCandidateFixtureReplay is the first actual authenticated fixture
// vertical slice: validate initial signed trust; obtain a key from actual
// card/seat/leaf/personal age unwrap/HPKE root secret; open the actual
// candidate-format roster and signed emergency membership; authenticate
// current Snapshot and Commit Changes via exact fixture root locators;
// and run the shared private pure whole-Commit worklist. It supports only
// initial control contexts with bounded direct tree paths, not general product
// Root transition, path-index, revocation, storage or durable pin logic.
func RunCandidateFixtureReplay(ctx context.Context, source candidateFixtureSource, in *CandidateFixtureInput, b CandidateFixtureBudget) (*CandidateFixtureReplayResult, error) {
	return secretmem.Run(func() (*CandidateFixtureReplayResult, error) { return runCandidateFixtureReplay(ctx, source, in, b) })
}

func runCandidateFixtureReplay(ctx context.Context, source candidateFixtureSource, in *CandidateFixtureInput, b CandidateFixtureBudget) (*CandidateFixtureReplayResult, error) {
	if source == nil || in == nil || in.PathMode > CandidateFixturePositionalIndexedPath || in.PathMode == CandidateFixturePositionalIndexedPath && in.Cut != nil {
		return nil, artifact.ErrInvalid
	}
	reader, err := source.candidateOperation()
	if err != nil {
		return nil, err
	}
	if len(in.Commits) > b.Replay.MaxCommits {
		return nil, nextwire.ErrPayloadBudget
	}
	trust, err := checkCandidateInitialTrust(ctx, reader, in, b)
	if err != nil {
		return nil, err
	}
	scope, err := candidateOpenScope(ctx, reader, trust, in.Identity, b)
	if err != nil {
		return nil, err
	}
	defer scope.close()
	base, err := candidateSnapshot(ctx, reader, scope, trust.anchor, &in.Snapshot, b)
	if err != nil {
		return nil, err
	}
	records, err := candidateCommitRecords(ctx, reader, base.scope, in.Commits, b)
	if err != nil {
		return nil, err
	}

	core, err := replayEpochCore(base.scope.trust.anchor, base.candidates, records, b.Replay)
	if err != nil {
		return nil, err
	}
	digest, err := nextwire.SuppliedSnapshotDigest(core.live, trust.anchor.body.Scope, scope.key, b.Payload)
	if err != nil {
		return nil, err
	}
	out := candidateReplayResult(core, digest)
	out.BootstrapRosterPages = scope.bootstrapPages
	out.RoleRosterPages = scope.rolePages
	out.RoleTreeObjects = scope.roleTreeObjects
	out.ReaderHPKEOpens = scope.readerHPKEOpens
	out.IndexedPathLoads = trust.pathIndexLoads
	out.IndexedPathPageLoads = trust.pathPageLoads
	out.IndexedPathBatches = trust.pathBatches
	var cut *AnchorProof
	if in.Cut != nil {
		cut, err = candidateCheckCut(ctx, reader, scope, core, in.Cut, b)
		if err != nil {
			return nil, err
		}
		out.CheckedSuccessor = &cut.ref
	}
	if len(in.MaterialReads) > 0 {
		material := candidateMaterialContext{reader: reader, input: in, base: base, core: core, records: records, cut: cut, budget: b.Material}
		out.MaterialReads, err = material.read(ctx)
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func candidateSnapshot(ctx context.Context, reader candidateObjectReader, s *candidateAuthenticatedScope, a *AnchorProof, loc *CandidateFixtureLocator, b CandidateFixtureBudget) (*candidateAuthenticatedSnapshot, error) {
	if err := candidateOwner(loc, a.ref, CandidateFixtureSnapshotRoot); err != nil {
		return nil, err
	}
	pack, err := candidateFetchPack(ctx, reader, loc, a, a.body.Snapshot, nextwire.Snapshot, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	plain, err := candidateOpenPack(pack, s.key, b.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	candidates, err := nextwire.DecodeSnapshot(plain, b.Payload)
	if err != nil {
		return nil, err
	}

	digest, err := nextwire.SuppliedSnapshotDigest(candidates, a.body.Scope, s.key, b.Payload)
	if err != nil {
		return nil, err
	}
	if digest != a.body.SnapshotDigest {
		return nil, ErrSnapshotAuditMismatch
	}
	return &candidateAuthenticatedSnapshot{scope: s, candidates: candidates, pack: pack}, nil
}

func candidateCommit(ctx context.Context, reader candidateObjectReader, s *candidateAuthenticatedScope, loc *CandidateFixtureLocator, b CandidateFixtureBudget) (*candidateAuthenticatedCommit, error) {
	a := s.trust.anchor
	wire, err := candidateRecord(ctx, reader, loc, CandidateFixtureCommitRoot, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	commit, err := nextwire.DecodeCommit(wire, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	if commit.Ref != loc.Owner || commit.Commit.Anchor != a.ref {
		return nil, ErrReference
	}
	if commit.Commit.Workspace != a.body.Workspace || commit.Commit.Scope != a.body.Scope {
		return nil, ErrLink
	}
	role, err := s.roleFor(ctx, reader, commit.Commit.Author, nil, b)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(role.person.Rights, nextwire.WriteRight) {
		return nil, artifact.ErrAuthority
	}
	if err = nextwire.VerifyStatementSignature(nextwire.CommitStatement, commit.Body, commit.Signature, role.card, b.MaxRecordBytes); err != nil {
		return nil, err
	}
	pack, err := candidateFetchPack(ctx, reader, loc, a, commit.Commit.Changes, nextwire.Changes, b.MaxPackBytes)
	if err != nil {
		return nil, err
	}
	plain, err := candidateOpenPack(pack, s.key, b.Payload.MaxBytes)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	ch, err := nextwire.DecodeChangesPayload(plain, b.Payload)
	if err != nil {
		return nil, err
	}
	if ch.ObservedAnchor != a.ref {
		return nil, ErrReference
	}

	if ch.Origin != nil {
		return nil, ErrHandoverUnsupported
	} // this narrow initial fixture only direct writes
	return &candidateAuthenticatedCommit{scope: s, record: replayRecord{anchor: a, ref: commit.Ref, author: commit.Commit.Author, changes: ch, plaintextDigest: sha256.Sum256(plain)}}, nil
}

func candidateCommitRecords(ctx context.Context, reader candidateObjectReader, scope *candidateAuthenticatedScope, locs []CandidateFixtureLocator, b CandidateFixtureBudget) ([]*replayRecord, error) {
	records := make([]*replayRecord, 0, len(locs))
	for i := range locs {
		c, err := candidateCommit(ctx, reader, scope, &locs[i], b)
		if err != nil {
			return nil, err
		}
		if c.scope != scope {
			return nil, ErrReference
		}
		records = append(records, &c.record)
	}
	return records, nil
}

func candidateReplayResult(core *replayCoreResult, digest nextwire.SnapshotDigest) *CandidateFixtureReplayResult {
	out := &CandidateFixtureReplayResult{Live: make([]nextwire.VersionID, 0, len(core.live)), Applied: core.applied, Pending: []ReplayCommitObservation{}, Tombstones: []nextwire.VersionID{}, ViewDigest: digest}
	for i := range core.live {
		v := &core.live[i]
		out.Live = append(out.Live, v.Version)
		if v.Value == nil {
			out.Tombstones = append(out.Tombstones, v.Version)
		}
	}
	for _, o := range core.observations {
		if o.State != ReplayAppliedSupplied {
			out.Pending = append(out.Pending, o)
		}
	}
	return out
}
