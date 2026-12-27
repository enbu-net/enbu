package nexttrust

import (
	"bytes"
	"context"
	"slices"
	"sort"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

// CandidateStreamedCoveredVersionState describes an original version in the
// exact independently accepted immediate ordinary successor projection. It is
// not a lifetime/retention guarantee or permission to delete anything.
type CandidateStreamedCoveredVersionState uint8

const (
	CandidateStreamedCoveredLive CandidateStreamedCoveredVersionState = iota + 1
	CandidateStreamedCoveredTombstone
	CandidateStreamedCoveredSuperseded
)

type CandidateStreamedCoveredVersion struct {
	Version nextwire.VersionID
	State   CandidateStreamedCoveredVersionState
}

// CandidateStreamedCoveredObservation is an opaque read-only observation. No
// marker, cleanup, prior authorization upgrade, or persistence consumes it.
type CandidateStreamedCoveredObservation struct {
	source        CandidateOCIRootBinding
	before, after nextwire.RecordRef
	versions      []CandidateStreamedCoveredVersion
}

func (p *CandidateStreamedCoveredObservation) Versions() ([]CandidateStreamedCoveredVersion, error) {
	if p == nil || len(p.versions) == 0 || p.before == p.after || p.source.Manifest == (CandidateOCIManifestID{}) {
		return nil, artifact.ErrInvalid
	}
	return slices.Clone(p.versions), nil
}

// ObserveCandidateStreamedCoveredSuccessor independently authenticates the
// exact signed original local intent and remotely published source again,
// then independently reopens the same member's immediate accepted successor.
// Each phase has its own explicit bound. Unsupported/missing/inconsistent
// evidence is an error with no observation (Review/Unknown at the caller).
// Old roots must still be readable. No keys or signer from the Authority,
// no history beyond one ordinary same-audience successor, and no mutations.
func ObserveCandidateStreamedCoveredSuccessor(ctx context.Context, transport CandidateOCITransport, oldSource, newSource *CandidateDeltaFixtureReader, old, current *CandidateScaleMemberWriterInput, coverage *CandidateFixtureLocator, wire []byte, originalBudget CandidateCreationBudget, currentBudget CandidateFixtureBudget, oci CandidateOCIBudget, limit int) (*CandidateStreamedCoveredObservation, error) {
	if err := candidateStreamedCoveredContext(oldSource, newSource, old, current, coverage); err != nil {
		return nil, err
	}
	if transport == nil {
		return nil, artifact.ErrInvalid
	}
	// Caller-provided pointers and the old signed bytes cannot change the
	// checked position or exact Coverage locator during transport callbacks.
	prior, next, loc := *old, *current, *coverage
	resolve := func(ctx context.Context, p *candidateStagedPrefix) (candidateMaterialReadSpool, error) {
		return candidateResolvePublishedStreamedCompletion(ctx, transport, p, originalBudget, oci)
	}
	actual, err := candidateRecoverStreamedIntent(ctx, oldSource, &prior, wire, resolve, originalBudget, oci, limit)
	if err != nil {
		return nil, err
	}
	return secretmem.Run(func() (*CandidateStreamedCoveredObservation, error) {
		return candidateObserveStreamedCovered(ctx, oldSource, newSource, &prior, &next, &loc, actual, originalBudget, currentBudget, oci)
	})
}

func candidateStreamedCoveredContext(oldSource, newSource *CandidateDeltaFixtureReader, old, current *CandidateScaleMemberWriterInput, coverage *CandidateFixtureLocator) error {
	if oldSource == nil || newSource == nil || coverage == nil {
		return artifact.ErrInvalid
	}
	if err := old.checkPosition(); err != nil {
		return err
	}
	if err := current.checkPosition(); err != nil {
		return err
	}
	if len(old.Selected) != 0 || len(old.Edits) != 0 || len(current.Selected) != 0 || len(current.Edits) != 0 {
		return artifact.ErrInvalid
	}
	a, z := &old.Expected, &current.Expected
	if old.Device != current.Device || old.Genesis != current.Genesis || old.Root != current.Root || old.Grant != current.Grant || old.Witness.mode != current.Witness.mode || a.Workspace != z.Workspace || a.Scope != z.Scope || a.Device != z.Device || a.Root != z.Root || a.Grant != z.Grant || a.Term != z.Term || a.Sequence == ^uint64(0) || z.Sequence != a.Sequence+1 || !candidateScaleReceiptLocator(coverage, z.Anchor, CandidateFixtureCoverageRoot) {
		return ErrCandidatePinIdentity
	}
	if current.Witness.owners[a.Anchor] != old.Witness.anchor || !current.Witness.verified[a.Anchor].valid() {
		return ErrCandidatePinIdentity
	}
	aProof, zProof := old.Witness.verified[a.Anchor], current.Witness.verified[z.Anchor]
	if err := candidateStreamedCoveredSuccessor(aProof, zProof); err != nil {
		return err
	}
	return nil
}

func candidateStreamedCoveredSuccessor(old, current *AnchorProof) error {
	if !old.valid() || !current.valid() || !sameTerm(old, current) || old.body.Seq == ^uint64(0) || current.body.Seq != old.body.Seq+1 || current.body.Previous == nil || *current.body.Previous != old.ref || current.body.Deletions != nil || !candidateUnchangedKeys(old, current) {
		return ErrHandoverUnsupported
	}
	h, err := candidateOrdinaryPreservedHorizon(old)
	if err != nil || current.body.Horizon == nil || *current.body.Horizon != h {
		return ErrHandoverUnsupported
	}
	return nil
}

func candidateObserveStreamedCovered(ctx context.Context, oldSource, newSource *CandidateDeltaFixtureReader, old, current *CandidateScaleMemberWriterInput, coverage *CandidateFixtureLocator, actual *VerifiedCandidateStreamedIntent, originalBudget CandidateCreationBudget, currentBudget CandidateFixtureBudget, oci CandidateOCIBudget) (*CandidateStreamedCoveredObservation, error) {
	oldAccess := candidateStreamedIntentAccess(old)
	oldReader, oldScope, err := candidateOpenMemberPendingReader(ctx, oldSource, &oldAccess, originalBudget.Fixture)
	if err != nil {
		return nil, err
	}
	defer oldScope.close()
	currentAccess := candidateStreamedIntentAccess(current)
	reader, scope, err := candidateOpenMemberPendingReader(ctx, newSource, &currentAccess, currentBudget)
	if err != nil {
		return nil, err
	}
	defer scope.close()
	if err = candidateStreamedCoveredSuccessor(oldScope.trust.anchor, scope.trust.anchor); err != nil {
		return nil, err
	}

	// Recover exact original private values from the already authenticated
	// encrypted prefix. Never treat a caller supplied version or digest as
	// the original value. The remote manifest/prefix/all materials were
	// verified independently by signed intent recovery above.
	p := actual.reopened.checked
	encoding := p.root.encoding
	staged := &CandidateStreamedStagedInput{Binding: encoding.binding, Record: p.record, Changes: p.changes, Manifest: encoding.wire, Versions: p.versions}
	prefix, err := candidateCheckedStagedPrefix(staged, &old.Expected, originalBudget, oci)
	if err != nil {
		return nil, err
	}
	originalReader := &candidateStreamedPrefixReader{base: oldReader, loc: staged.Binding.Locator, prefix: prefix.prefix, record: staged.Record, changes: staged.Changes}
	original, err := candidateCommit(ctx, originalReader, oldScope, &staged.Binding.Locator, originalBudget.Fixture)
	if err != nil {
		return nil, err
	}
	rec := &original.record
	defer candidateClearMemberEdits(rec.changes.Edits)
	if !rec.valid() || rec.author != old.Device || rec.ref != staged.Binding.Locator.Owner || rec.changes.Origin != nil {
		return nil, ErrReference
	}
	versions, err := candidateReopenedVersions(rec, prefix, originalBudget)
	if err != nil {
		return nil, err
	}
	delta, err := candidateCutCoverage(ctx, reader, scope, scope.trust.anchor, coverage, currentBudget)
	if err != nil {
		return nil, err
	}
	if len(delta.Handles) != 0 || !candidateCoveredContains(delta.Covered, rec.ref.Statement) {
		return nil, ErrCandidateCoverageMismatch
	}
	snapshot, err := candidateSnapshot(ctx, reader, scope, scope.trust.anchor, &current.Witness.snapshot, currentBudget)
	if err != nil {
		return nil, err
	}
	defer (&candidateMemberWriterReplay{snapshot: snapshot}).close()
	material := &candidateMaterialContext{reader: reader, budget: currentBudget.Material}
	states, err := candidateCoveredStreamedVersions(ctx, material, scope, &current.Witness.snapshot, rec, versions, snapshot.candidates, delta.Covered)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	return &CandidateStreamedCoveredObservation{source: staged.Binding, before: old.Expected.Anchor, after: current.Expected.Anchor, versions: states}, nil
}

func candidateCoveredStreamedVersions(ctx context.Context, material *candidateMaterialContext, scope *candidateAuthenticatedScope, loc *CandidateFixtureLocator, rec *replayRecord, versions []nextwire.VersionID, snapshot []nextwire.SnapshotCandidate, covered []nextwire.StatementID) ([]CandidateStreamedCoveredVersion, error) {
	states := make([]CandidateStreamedCoveredVersion, len(versions))
	for i, id := range versions {
		v := candidateFindVersion(snapshot, id)
		edit := &rec.changes.Edits[i]
		state, err := candidateCoveredStreamedVersion(ctx, material, scope, loc, rec.author, edit, id, v, snapshot, covered)
		if err != nil {
			return nil, err
		}
		states[i] = CandidateStreamedCoveredVersion{Version: id, State: state}
	}
	return states, nil
}

func candidateCoveredStreamedVersion(ctx context.Context, material *candidateMaterialContext, scope *candidateAuthenticatedScope, loc *CandidateFixtureLocator, author nextwire.DeviceID, edit *nextwire.Edit, id nextwire.VersionID, v *nextwire.SnapshotCandidate, snapshot []nextwire.SnapshotCandidate, covered []nextwire.StatementID) (CandidateStreamedCoveredVersionState, error) {
	if v == nil {
		// Only the independently accepted exact projection plus a current
		// other version of the same artifact from this very Cut supports the
		// narrow superseded observation. Absence alone is Unknown.
		if candidateCoveredReplacement(snapshot, covered, id) {
			return CandidateStreamedCoveredSuperseded, nil
		}
		return 0, ErrCandidateCoverageMismatch
	}
	if v.Author != author || v.Previous != nil || (edit.Value == nil) != (v.Value == nil) {
		return 0, ErrSnapshotAuditMismatch
	}
	if v.Value == nil {
		return CandidateStreamedCoveredTombstone, nil
	}
	if !candidateExactStreamedValue(v.Value, edit.Value) {
		return 0, ErrSnapshotAuditMismatch
	}
	if material.budget.MaxRequests < 1 {
		return 0, nextwire.ErrPayloadBudget
	}
	material.budget.MaxRequests--
	got, err := material.readSelected(ctx, &CandidateFixtureMaterialRequest{Version: id, Mode: CandidateMaterialFull, Source: CandidateMaterialSuccessorRoot}, &candidateMaterialSource{value: v.Value, anchor: scope.trust.anchor, locator: loc})
	if err != nil {
		return 0, err
	}
	if got.VerifiedBytes != edit.Value.Material.Blob.Size || got.Digest != edit.Value.Material.Blob.SHA256 {
		return 0, ErrCandidateMaterialDigest
	}
	return CandidateStreamedCoveredLive, nil
}

// Both authenticated arrays are canonically sorted. Restrict lookup to the
// exact artifact's current candidates, not one complete scan per edit.
func candidateCoveredContains(covered []nextwire.StatementID, id nextwire.StatementID) bool {
	i := sort.Search(len(covered), func(i int) bool { return bytes.Compare(covered[i][:], id[:]) >= 0 })
	return i < len(covered) && covered[i] == id
}
func candidateCoveredReplacement(snapshot []nextwire.SnapshotCandidate, covered []nextwire.StatementID, id nextwire.VersionID) bool {
	i := sort.Search(len(snapshot), func(i int) bool { return bytes.Compare(snapshot[i].Version.Artifact[:], id.Artifact[:]) >= 0 })
	for ; i < len(snapshot) && snapshot[i].Version.Artifact == id.Artifact; i++ {
		v := snapshot[i].Version
		if v != id && candidateCoveredContains(covered, v.Commit) {
			return true
		}
	}
	return false
}
