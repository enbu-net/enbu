package nexttrust

import (
	"context"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

type CandidateFixtureReaderAdmission struct {
	Participant   nextwire.DeviceID
	Identity      *agefile.HybridIdentity
	Commits       []CandidateFixtureLocator
	Cut           CandidateFixtureCut
	MaterialReads []CandidateFixtureMaterialRequest
}
type CandidateFixtureAdmissionSeriesInput struct {
	Initial    CandidateFixtureInput
	Admissions []CandidateFixtureReaderAdmission
}
type CandidateFixtureAdmissionSeriesBudget struct {
	Fixture       CandidateFixtureBudget
	MaxAdmissions int
}
type CandidateFixtureAdmissionSeriesObservation struct {
	Admissions                          []CandidateFixtureAdmissionObservation
	InitialBootstrapPages, AddedDevices int
	FinalGeneration                     uint64
	InitialObjectReads                  int
	AdmissionObjectReads                []int
	InitialManifestReads                int
	AdmissionManifestReads              []int
}

// RunCandidateFixtureAdmissionSeries repeats only the narrow monotonic
// add-reader transition. The first emergency roster is verified once;
// subsequent reads use checked changed pages, selected roles and the
// in-operation membership inventory. Each epoch has fresh exact object
// read context. No removals, persistent pin, provider writes or claim
// of complete production admission/revocation are implied.
func RunCandidateFixtureAdmissionSeries(ctx context.Context, source candidateFixtureSource, in *CandidateFixtureAdmissionSeriesInput, b *CandidateFixtureAdmissionSeriesBudget) (*CandidateFixtureAdmissionSeriesObservation, error) {
	return secretmem.Run(func() (*CandidateFixtureAdmissionSeriesObservation, error) {
		return runCandidateFixtureAdmissionSeries(ctx, source, in, b)
	})
}
func runCandidateFixtureAdmissionSeries(ctx context.Context, source candidateFixtureSource, in *CandidateFixtureAdmissionSeriesInput, b *CandidateFixtureAdmissionSeriesBudget) (*CandidateFixtureAdmissionSeriesObservation, error) {
	if source == nil || in == nil || b == nil || len(in.Initial.Commits) != 0 || in.Initial.Cut != nil || len(in.Initial.MaterialReads) != 0 || in.Initial.PathMode > CandidateFixtureSparseIndexedPath {
		return nil, artifact.ErrInvalid
	}
	if len(in.Admissions) > b.MaxAdmissions {
		return nil, nextwire.ErrPayloadBudget
	}
	reader, err := source.candidateOperation()
	if err != nil {
		return nil, err
	}
	initialReader := &candidateCountingReader{reader: reader}
	trust, err := checkCandidateInitialTrust(ctx, initialReader, &in.Initial, b.Fixture)
	if err != nil {
		return nil, err
	}
	old, err := candidateOpenScope(ctx, initialReader, trust, in.Initial.Identity, b.Fixture)
	if err != nil {
		return nil, err
	}
	snap, err := candidateSnapshot(ctx, initialReader, old, trust.anchor, &in.Initial.Snapshot, b.Fixture)
	if err != nil {
		old.close()
		return nil, err
	}
	out := &CandidateFixtureAdmissionSeriesObservation{Admissions: make([]CandidateFixtureAdmissionObservation, 0, len(in.Admissions)), InitialBootstrapPages: old.bootstrapPages, FinalGeneration: trust.anchor.body.Keys.Generation, InitialObjectReads: initialReader.reads, AdmissionObjectReads: make([]int, 0, len(in.Admissions))}
	out.InitialManifestReads = candidateSeriesManifestReads(reader)
	out.AdmissionManifestReads = make([]int, 0, len(in.Admissions))
	return runCandidateSeriesSteps(ctx, source, in, b, old, snap, out)
}

func runCandidateSeriesSteps(ctx context.Context, source candidateFixtureSource, in *CandidateFixtureAdmissionSeriesInput, b *CandidateFixtureAdmissionSeriesBudget, old *candidateAuthenticatedScope, snap *candidateAuthenticatedSnapshot, out *CandidateFixtureAdmissionSeriesObservation) (*CandidateFixtureAdmissionSeriesObservation, error) {
	defer func() { old.close() }()
	trust := old.trust
	previous := []*AnchorProof{trust.anchor}
	// Only the explicit delta candidate needs prior verified ownership
	// context; normal fixture readers retain their existing behavior.
	delta, carriesOwners := source.(*CandidateDeltaFixtureReader)
	verifiedOwners := make(map[nextwire.RecordRef]*AnchorProof)
	if carriesOwners {
		verifiedOwners[trust.anchor.ref] = trust.anchor
	}
	loc := &in.Initial.Snapshot
	for i := range in.Admissions {
		entry := &in.Admissions[i]
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var op candidateObjectReader
		var err error
		if carriesOwners {
			op, err = delta.candidateSeriesOperation(verifiedOwners)
		} else {
			op, err = source.candidateOperation()
		}
		if err != nil {
			return nil, err
		}
		counted := &candidateCountingReader{reader: op}
		checked, err := candidateSeriesAdmissionStep(ctx, counted, old, snap, loc, in.Initial.Identity, entry, previous, b.Fixture)
		if err != nil {
			return nil, err
		}
		cut := checked.scope.trust.anchor
		if carriesOwners {
			verifiedOwners[cut.ref] = cut
		}

		old.close()
		old = checked.scope
		snap = checked.snapshot
		loc = &entry.Cut.Snapshot
		if len(previous) == 2 {
			previous[0] = previous[1]
			previous[1] = cut
		} else {
			previous = append(previous, cut)
		}
		out.Admissions = append(out.Admissions, *checked.observation)
		out.AdmissionObjectReads = append(out.AdmissionObjectReads, counted.reads)
		out.AdmissionManifestReads = append(out.AdmissionManifestReads, candidateSeriesManifestReads(op))
		out.AddedDevices++
		out.FinalGeneration = cut.body.Keys.Generation
	}
	return out, nil
}
func candidateSeriesAdmissionStep(ctx context.Context, reader candidateObjectReader, old *candidateAuthenticatedScope, snap *candidateAuthenticatedSnapshot, loc *CandidateFixtureLocator, identity *agefile.HybridIdentity, entry *CandidateFixtureReaderAdmission, previous []*AnchorProof, b CandidateFixtureBudget) (*candidateAdmissionChecked, error) {
	if entry.Identity == nil || entry.Participant == old.trust.device {
		return nil, artifact.ErrInvalid
	}
	if len(entry.Commits) > b.Replay.MaxCommits {
		return nil, nextwire.ErrPayloadBudget
	}
	commits, err := candidateCommitRecords(ctx, reader, old, entry.Commits, b)
	if err != nil {
		return nil, err
	}
	core, err := replayEpochCore(old.trust.anchor, snap.candidates, commits, b.Replay)
	if err != nil {
		return nil, err
	}
	input := &CandidateFixtureAdmissionInput{Initial: CandidateFixtureInput{Snapshot: *loc, Device: old.trust.device, Identity: identity}, Commits: entry.Commits, Cut: entry.Cut, Mode: CandidateFixtureAddReader, Participant: entry.Participant, ParticipantIdentity: entry.Identity, MaterialReads: entry.MaterialReads}
	return candidateAdmissionStep(ctx, reader, old, snap, core, input, previous, b)
}
func checkAdmissionSeriesSkips(previous []*AnchorProof, cut *AnchorProof) error {
	for i, ref := range cut.body.Keys.Skips {
		seq := cut.body.Seq - (uint64(1) << i)
		for _, p := range previous {
			if p.body.Seq == seq && p.ref != ref {
				return ErrReference
			}
		}
	}
	return nil
}

type candidateCountingReader struct {
	reader candidateObjectReader
	reads  int
}

func (r *candidateCountingReader) Get(ctx context.Context, loc *CandidateFixtureLocator, id nextwire.ObjectID, maxBytes int) ([]byte, error) {
	r.reads++
	return r.reader.Get(ctx, loc, id, maxBytes)
}

func (r *candidateCountingReader) candidateCanBatch() bool {
	b, ok := r.reader.(candidateBatchObjectReader)
	return ok && b.candidateCanBatch()
}
func (r *candidateCountingReader) candidateBatch(ctx context.Context, loc *CandidateFixtureLocator, ids []nextwire.ObjectID, maxBytes int) ([][]byte, error) {
	b, ok := r.reader.(candidateBatchObjectReader)
	if !ok || !b.candidateCanBatch() {
		return nil, ErrHandoverUnsupported
	}
	raw, err := b.candidateBatch(ctx, loc, ids, maxBytes)
	if err == nil {
		r.reads += len(ids)
	}
	return raw, err
}

// Only completed successful exact local OCI manifest loads are counted.
// This is not a provider-independent transport request count (retries,
// redirects, and errors are not included).
func candidateSeriesManifestReads(r candidateObjectReader) int {
	switch source := r.(type) {
	case *candidateOCIReadSession:
		return len(source.manifests)
	case *candidateDeltaSession:
		return candidateSeriesManifestReads(source.reader)
	default:
		return 0
	}
}
